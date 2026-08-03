package parse

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/moeghifar/hawkeye/lib/paginate"
	docentity "github.com/moeghifar/hawkeye/module/docs/entity"
	document "github.com/moeghifar/hawkeye/module/docs/usecase/document"
	"github.com/moeghifar/hawkeye/module/parses/entity"
	"github.com/moeghifar/hawkeye/module/parses/repository/object"
	"github.com/moeghifar/hawkeye/module/parses/repository/parser"
	parsesvc "github.com/moeghifar/hawkeye/module/parses/service/parse"
)

// Queue hands a document to the background worker.
type Queue interface {
	Enqueue(docID string) bool
}

// Options are the orchestration knobs that come from config.
type Options struct {
	BatchSize int
}

type useCase struct {
	parses  parsesvc.ParseService
	parser  parser.ParserRepository
	objects object.ObjectRepository
	docs    document.DocumentUsecase
	queue   Queue
	opts    Options
}

func Init(
	parses parsesvc.ParseService,
	parserRepo parser.ParserRepository,
	objects object.ObjectRepository,
	docs document.DocumentUsecase,
	queue Queue,
	opts Options,
) *useCase {
	if opts.BatchSize < 1 {
		opts.BatchSize = 5
	}
	return &useCase{
		parses:  parses,
		parser:  parserRepo,
		objects: objects,
		docs:    docs,
		queue:   queue,
		opts:    opts,
	}
}

func (uc *useCase) Start(ctx context.Context, docIDs []string) []StartResult {
	results := make([]StartResult, 0, len(docIDs))

	for _, id := range docIDs {
		if _, err := uc.docs.GetByID(ctx, id); err != nil {
			results = append(results, StartResult{DocID: id, Reason: ReasonNotFound})
			continue
		}

		// Claiming is atomic, so a second request for a document already being
		// parsed is accepted-but-not-restarted rather than a duplicate job.
		claimed, err := uc.docs.ClaimForParsing(ctx, id)
		if err != nil {
			slog.ErrorContext(ctx, "claim for parsing failed", "doc_id", id, "error", err)
			results = append(results, StartResult{DocID: id, Reason: ReasonNotFound})
			continue
		}
		if !claimed {
			results = append(results, StartResult{DocID: id, Reason: ReasonAlreadyParsing})
			continue
		}

		if !uc.queue.Enqueue(id) {
			// Queue full: release the claim so the document stays retryable.
			_ = uc.docs.SetParseState(ctx, id, docentity.ParseStateIdle)
			results = append(results, StartResult{DocID: id, Reason: "queue_full"})
			continue
		}

		results = append(results, StartResult{DocID: id, Accepted: true})
	}

	return results
}

// Run parses one document: triage, then batch by batch, text and image
// together, updating progress as each batch lands.
func (uc *useCase) Run(ctx context.Context, docID string) error {
	doc, err := uc.docs.GetByID(ctx, docID)
	if err != nil {
		return fmt.Errorf("parses.Run: %w", err)
	}

	// liteparse is stateless, so every call re-uploads the document.
	open := func() (io.ReadCloser, error) { return uc.objects.Get(ctx, doc.ObjectKey) }

	pages, err := uc.triage(ctx, doc.Filename, open)
	if err != nil {
		return uc.fail(ctx, docID, err)
	}
	if err := uc.docs.SetTotalPage(ctx, docID, len(pages)); err != nil {
		return uc.fail(ctx, docID, err)
	}

	for _, batch := range planBatches(pages, uc.opts.BatchSize) {
		if err := uc.runBatch(ctx, docID, doc.Filename, open, batch); err != nil {
			return uc.fail(ctx, docID, err)
		}
	}

	if err := uc.docs.SetParseState(ctx, docID, docentity.ParseStateFinished); err != nil {
		return fmt.Errorf("parses.Run: %w", err)
	}
	slog.InfoContext(ctx, "document parsed", "doc_id", docID, "pages", len(pages))
	return nil
}

func (uc *useCase) triage(ctx context.Context, filename string, open func() (io.ReadCloser, error)) ([]parser.PageTriage, error) {
	body, err := open()
	if err != nil {
		return nil, err
	}
	defer body.Close()

	return uc.parser.Triage(ctx, filename, body)
}

// runBatch parses one batch's text and renders its images, then stores a row
// per page and advances the document's progress by the batch size.
func (uc *useCase) runBatch(
	ctx context.Context,
	docID, filename string,
	open func() (io.ReadCloser, error),
	batch Batch,
) error {
	texts, err := withBody(open, func(body io.ReadCloser) ([]parser.PageText, error) {
		return uc.parser.Text(ctx, filename, body, batch.Pages, batch.OCR)
	})
	if err != nil {
		return fmt.Errorf("pages %v: %w", batch.Pages, err)
	}

	images, err := withBody(open, func(body io.ReadCloser) ([]parser.PageImage, error) {
		return uc.parser.Images(ctx, filename, body, batch.Pages)
	})
	if err != nil {
		return fmt.Errorf("pages %v: %w", batch.Pages, err)
	}

	png := make(map[int][]byte, len(images))
	for _, img := range images {
		png[img.Page] = img.PNG
	}

	for _, text := range texts {
		if err := uc.parses.SavePage(ctx, parsesvc.SavePageInput{
			DocsID: docID,
			Page:   text.Page,
			Text:   text.Text,
			PNG:    png[text.Page],
		}); err != nil {
			return fmt.Errorf("page %d: %w", text.Page, err)
		}
	}

	// Progress moves per batch rather than per document: a large parse runs for
	// the better part of an hour, and a UI stuck at 0% looks broken.
	if err := uc.docs.AdvanceParsed(ctx, docID, len(texts)); err != nil {
		return err
	}
	return nil
}

// withBody opens the document, runs one parser call, and always closes the
// body — the pattern repeats for every call because the parser is stateless.
func withBody[T any](open func() (io.ReadCloser, error), call func(io.ReadCloser) ([]T, error)) ([]T, error) {
	body, err := open()
	if err != nil {
		return nil, err
	}
	defer body.Close()

	return call(body)
}

// fail returns the document to IDLE so it stays retryable. Pages already
// written are kept: re-running replaces them in place.
func (uc *useCase) fail(ctx context.Context, docID string, cause error) error {
	if err := uc.docs.SetParseState(ctx, docID, docentity.ParseStateIdle); err != nil {
		slog.ErrorContext(ctx, "could not reset parse state", "doc_id", docID, "error", err)
	}
	return fmt.Errorf("parses.Run: %w", cause)
}

func (uc *useCase) GetByID(ctx context.Context, id string) (entity.Parse, error) {
	parse, err := uc.parses.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.Parse{}, err
		}
		return entity.Parse{}, fmt.Errorf("parses.GetByID: %w", err)
	}
	return parse, nil
}

func (uc *useCase) OpenImage(ctx context.Context, id string) (io.ReadCloser, error) {
	rc, err := uc.parses.OpenImage(ctx, id)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("parses.OpenImage: %w", err)
	}
	return rc, nil
}

func (uc *useCase) ListOffset(ctx context.Context, docID string, page paginate.Offset) (parsesvc.ListResult, error) {
	if _, err := uc.docs.GetByID(ctx, docID); err != nil {
		return parsesvc.ListResult{}, entity.ErrDocNotFound
	}
	return uc.parses.ListOffset(ctx, docID, page)
}

func (uc *useCase) ListCursor(ctx context.Context, docID string, page paginate.Cursor) (parsesvc.CursorResult, error) {
	if _, err := uc.docs.GetByID(ctx, docID); err != nil {
		return parsesvc.CursorResult{}, entity.ErrDocNotFound
	}
	return uc.parses.ListCursor(ctx, docID, page)
}

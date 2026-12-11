package document

import (
	"context"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// The parse lifecycle is published so the parses module can drive it through
// this interface rather than reaching into the docs internals.

func (uc *useCase) QueueForParsing(ctx context.Context, id string) (bool, error) {
	return uc.doc.QueueForParsing(ctx, id)
}

func (uc *useCase) ClaimQueued(ctx context.Context, id string) (bool, error) {
	return uc.doc.ClaimQueued(ctx, id)
}

func (uc *useCase) ClaimNextQueued(ctx context.Context) (string, bool, error) {
	return uc.doc.ClaimNextQueued(ctx)
}

func (uc *useCase) SetParseState(ctx context.Context, id string, state entity.ParseState) error {
	return uc.doc.SetParseState(ctx, id, state)
}

func (uc *useCase) BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error {
	return uc.doc.BeginParse(ctx, id, total, ocrPages, alreadyDone)
}

func (uc *useCase) SetParseTotals(ctx context.Context, id string, total, ocrPages int) error {
	return uc.doc.SetParseTotals(ctx, id, total, ocrPages)
}

func (uc *useCase) FinishParse(ctx context.Context, id string, state entity.ParseState, parseErr string) error {
	return uc.doc.FinishParse(ctx, id, state, parseErr)
}

func (uc *useCase) AdvanceParsed(ctx context.Context, id string, delta int) error {
	return uc.doc.AdvanceParsed(ctx, id, delta)
}

func (uc *useCase) ResetStuckParsing(ctx context.Context) (int64, error) {
	return uc.doc.ResetStuckParsing(ctx)
}

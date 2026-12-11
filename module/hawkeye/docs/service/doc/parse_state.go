package doc

import (
	"context"
	"fmt"

	"github.com/moeghifar/hawkeye/module/hawkeye/docs/entity"
)

// The parse lifecycle carries no domain rules of its own — the repository
// enforces the interesting one (claiming is atomic) — so these only add error
// context on the way through.

func (s *service) QueueForParsing(ctx context.Context, id string) (bool, error) {
	queued, err := s.docs.QueueForParsing(ctx, id)
	if err != nil {
		return false, fmt.Errorf("docs.QueueForParsing: %w", err)
	}
	return queued, nil
}

func (s *service) ClaimQueued(ctx context.Context, id string) (bool, error) {
	claimed, err := s.docs.ClaimQueued(ctx, id)
	if err != nil {
		return false, fmt.Errorf("docs.ClaimQueued: %w", err)
	}
	return claimed, nil
}

func (s *service) ClaimNextQueued(ctx context.Context) (string, bool, error) {
	id, ok, err := s.docs.ClaimNextQueued(ctx)
	if err != nil {
		return "", false, fmt.Errorf("docs.ClaimNextQueued: %w", err)
	}
	return id, ok, nil
}

func (s *service) SetParseState(ctx context.Context, id string, state entity.ParseState) error {
	if err := s.docs.SetParseState(ctx, id, state); err != nil {
		return fmt.Errorf("docs.SetParseState: %w", err)
	}
	return nil
}

func (s *service) BeginParse(ctx context.Context, id string, total, ocrPages, alreadyDone int) error {
	if err := s.docs.BeginParse(ctx, id, total, ocrPages, alreadyDone); err != nil {
		return fmt.Errorf("docs.BeginParse: %w", err)
	}
	return nil
}

func (s *service) SetParseTotals(ctx context.Context, id string, total, ocrPages int) error {
	if err := s.docs.SetParseTotals(ctx, id, total, ocrPages); err != nil {
		return fmt.Errorf("docs.SetParseTotals: %w", err)
	}
	return nil
}

func (s *service) FinishParse(ctx context.Context, id string, state entity.ParseState, parseErr string) error {
	if err := s.docs.FinishParse(ctx, id, state, parseErr); err != nil {
		return fmt.Errorf("docs.FinishParse: %w", err)
	}
	return nil
}

func (s *service) AdvanceParsed(ctx context.Context, id string, delta int) error {
	if err := s.docs.AdvanceParsed(ctx, id, delta); err != nil {
		return fmt.Errorf("docs.AdvanceParsed: %w", err)
	}
	return nil
}

func (s *service) ResetStuckParsing(ctx context.Context) (int64, error) {
	n, err := s.docs.ResetStuckParsing(ctx)
	if err != nil {
		return 0, fmt.Errorf("docs.ResetStuckParsing: %w", err)
	}
	return n, nil
}

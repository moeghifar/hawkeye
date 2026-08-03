package doc

import (
	"context"
	"fmt"

	"github.com/moeghifar/hawkeye/module/docs/entity"
)

// The parse lifecycle carries no domain rules of its own — the repository
// enforces the interesting one (claiming is atomic) — so these only add error
// context on the way through.

func (s *service) ClaimForParsing(ctx context.Context, id string) (bool, error) {
	claimed, err := s.docs.ClaimForParsing(ctx, id)
	if err != nil {
		return false, fmt.Errorf("docs.ClaimForParsing: %w", err)
	}
	return claimed, nil
}

func (s *service) SetParseState(ctx context.Context, id string, state entity.ParseState) error {
	if err := s.docs.SetParseState(ctx, id, state); err != nil {
		return fmt.Errorf("docs.SetParseState: %w", err)
	}
	return nil
}

func (s *service) SetTotalPage(ctx context.Context, id string, total int) error {
	if err := s.docs.SetTotalPage(ctx, id, total); err != nil {
		return fmt.Errorf("docs.SetTotalPage: %w", err)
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

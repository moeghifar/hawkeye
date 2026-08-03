package document

import (
	"context"

	"github.com/moeghifar/hawkeye/module/docs/entity"
)

// The parse lifecycle is published so the parses module can drive it through
// this interface rather than reaching into the docs internals.

func (uc *useCase) ClaimForParsing(ctx context.Context, id string) (bool, error) {
	return uc.doc.ClaimForParsing(ctx, id)
}

func (uc *useCase) SetParseState(ctx context.Context, id string, state entity.ParseState) error {
	return uc.doc.SetParseState(ctx, id, state)
}

func (uc *useCase) SetTotalPage(ctx context.Context, id string, total int) error {
	return uc.doc.SetTotalPage(ctx, id, total)
}

func (uc *useCase) AdvanceParsed(ctx context.Context, id string, delta int) error {
	return uc.doc.AdvanceParsed(ctx, id, delta)
}

func (uc *useCase) ResetStuckParsing(ctx context.Context) (int64, error) {
	return uc.doc.ResetStuckParsing(ctx)
}

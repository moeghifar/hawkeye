// Package paginate holds the two pagination shapes every list endpoint in
// hawkeye must support: limit/offset (filterable, hard-capped) and cursor
// (keyset on created_at + id, no filters).
package paginate

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

const (
	// MaxLimit is the hard ceiling on an offset page, per spec.
	MaxLimit = 10000
	// DefaultLimit applies when the caller omits limit.
	DefaultLimit = 20
)

var ErrInvalidCursor = errors.New("invalid cursor")

// Offset is limit/offset pagination. Filters are allowed alongside it.
type Offset struct {
	Limit  int
	Offset int
}

// Normalize clamps user input into the allowed range.
func (o *Offset) Normalize() {
	if o.Limit <= 0 {
		o.Limit = DefaultLimit
	}
	if o.Limit > MaxLimit {
		o.Limit = MaxLimit
	}
	if o.Offset < 0 {
		o.Offset = 0
	}
}

// Cursor is keyset pagination over (created_at, id) descending. It carries no
// filters by design — the keyset is only stable over an unfiltered ordering.
type Cursor struct {
	// After is the position to resume from; zero value means "first page".
	After     *Position
	Limit     int
}

// Position is one keyset coordinate.
type Position struct {
	CreatedAt time.Time
	ID        string
}

func (c *Cursor) Normalize() {
	if c.Limit <= 0 {
		c.Limit = DefaultLimit
	}
	if c.Limit > MaxLimit {
		c.Limit = MaxLimit
	}
}

// Encode renders a position as an opaque token for the client.
func Encode(p Position) string {
	raw := p.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + p.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// Decode parses a token produced by Encode.
func Decode(token string) (Position, error) {
	if token == "" {
		return Position{}, ErrInvalidCursor
	}

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return Position{}, ErrInvalidCursor
	}

	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return Position{}, ErrInvalidCursor
	}

	createdAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return Position{}, ErrInvalidCursor
	}

	return Position{CreatedAt: createdAt, ID: parts[1]}, nil
}

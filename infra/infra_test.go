package infra

import "testing"

// The startup logs print both DSNs, so a leaked password here ends up in every
// log sink. Both DSN spellings must come out scrubbed.
func TestRedactDSN(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
		want string
	}{
		{
			name: "postgres url",
			dsn:  "postgres://postgres:s3cret@localhost:5432/hawkeye?sslmode=disable",
			want: "postgres://postgres:***@localhost:5432/hawkeye?sslmode=disable",
		},
		{
			name: "mysql dsn with credentials",
			dsn:  "user:s3cret@tcp(localhost:9306)/",
			want: "user:***@tcp(localhost:9306)/",
		},
		{
			name: "mysql dsn without credentials is untouched",
			dsn:  "tcp(localhost:9306)/",
			want: "tcp(localhost:9306)/",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactDSN(tc.dsn); got != tc.want {
				t.Errorf("redactDSN(%q) = %q, want %q", tc.dsn, got, tc.want)
			}
		})
	}
}

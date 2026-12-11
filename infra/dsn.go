package infra

import "strings"

// redactDSN drops the credentials from a DSN before it reaches the log. Both
// spellings we carry put them ahead of an "@" — postgres://user:pass@host and
// user:pass@tcp(host)/ — so cutting there covers both without parsing either.
func redactDSN(dsn string) string {
	scheme, rest, hasScheme := strings.Cut(dsn, "://")
	if !hasScheme {
		scheme, rest = "", dsn
	}

	creds, host, hasCreds := strings.Cut(rest, "@")
	if !hasCreds {
		return dsn
	}
	user, _, _ := strings.Cut(creds, ":")

	out := user + ":***@" + host
	if hasScheme {
		out = scheme + "://" + out
	}
	return out
}

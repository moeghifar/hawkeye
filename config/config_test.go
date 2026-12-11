package config

import (
	"bufio"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestEnvExampleCoversConfig fails when .env.example and the Config struct
// drift apart in either direction: a variable the code reads that the example
// never mentions is undiscoverable, and one the example still lists after the
// field is gone is a lie a reader will act on.
//
// AppVersion is the deliberate exception — it carries no env tag because it is
// injected by the linker.
func TestEnvExampleCoversConfig(t *testing.T) {
	inCode := map[string]bool{}
	collectEnvTags(reflect.TypeOf(Config{}), inCode)

	inFile := map[string]bool{}
	f, err := os.Open("../.env.example")
	if err != nil {
		t.Fatalf("open .env.example: %v", err)
	}
	defer f.Close()

	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		// A commented-out assignment still documents the variable — that is
		// how the ones with no safe default are written.
		line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
		name, _, ok := strings.Cut(line, "=")
		if !ok || !isEnvName(name) {
			continue
		}
		inFile[name] = true
	}
	if err := scan.Err(); err != nil {
		t.Fatalf("read .env.example: %v", err)
	}

	for name := range inCode {
		if !inFile[name] {
			t.Errorf("%s is read by config but missing from .env.example", name)
		}
	}
	// Compose-only variables are read by docker compose, not by envy, so they
	// are expected in the file and absent from the struct.
	composeOnly := map[string]bool{
		"COMPOSE_PROFILES": true,
		"HAWKEYE_VERSION":  true,
	}
	for name := range inFile {
		if !inCode[name] && !composeOnly[name] {
			t.Errorf("%s is in .env.example but nothing reads it", name)
		}
	}
}

func collectEnvTags(t reflect.Type, out map[string]bool) {
	for i := range t.NumField() {
		field := t.Field(i)
		if name, ok := field.Tag.Lookup("env"); ok {
			out[name] = true
			continue
		}
		if field.Type.Kind() == reflect.Struct {
			collectEnvTags(field.Type, out)
		}
	}
}

// isEnvName keeps prose out of the variable set: a comment can contain an "="
// (`?markdown=true`), and only an UPPER_SNAKE token is a variable.
func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != '_' && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

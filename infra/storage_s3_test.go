package infra

import "testing"

// parseEndpoint is the one piece of real logic in the S3 backend: everything
// else is a pass-through to minio-go. Compose writes a URL, AWS docs write a
// bare host, and getting the TLS flag wrong fails at the first upload.
func TestParseEndpoint(t *testing.T) {
	tests := []struct {
		name       string
		endpoint   string
		wantHost   string
		wantSecure bool
		wantErr    bool
	}{
		{name: "empty means aws over tls", endpoint: "", wantHost: "s3.amazonaws.com", wantSecure: true},
		{name: "http url", endpoint: "http://hawkeye-garage:3900", wantHost: "hawkeye-garage:3900"},
		{name: "https url is secure", endpoint: "https://s3.example.com", wantHost: "s3.example.com", wantSecure: true},
		{name: "bare host:port", endpoint: "localhost:9000", wantHost: "localhost:9000"},
		{name: "scheme with no host", endpoint: "http://", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			host, secure, err := parseS3Endpoint(tc.endpoint)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseS3Endpoint(%q) = %q, want error", tc.endpoint, host)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseS3Endpoint(%q): %v", tc.endpoint, err)
			}
			if host != tc.wantHost || secure != tc.wantSecure {
				t.Errorf("parseS3Endpoint(%q) = (%q, %v), want (%q, %v)",
					tc.endpoint, host, secure, tc.wantHost, tc.wantSecure)
			}
		})
	}
}

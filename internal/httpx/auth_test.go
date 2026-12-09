package httpx

import (
	"strings"
	"testing"

	"github.com/CarlOpenLab/omniflow/internal/model"
)

// An API key goes out under its own name, as a header or as a query
// parameter, and never as an Authorization header.
func TestAPIKeyAuth(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spec  Spec
		wants []string
	}{
		{
			name: "header",
			spec: Spec{Method: "GET", URL: "https://x.test/a?b=2", AuthType: model.AuthAPIKey,
				KeyName: "X-API-Key", KeyValue: "secret", KeyIn: model.APIKeyHeader},
			wants: []string{"-H 'X-API-Key: secret'", "https://x.test/a?b=2"},
		},
		{
			name: "query",
			spec: Spec{Method: "GET", URL: "https://x.test/a?b=2", AuthType: model.AuthAPIKey,
				KeyName: "api_key", KeyValue: "secret", KeyIn: model.APIKeyQuery},
			wants: []string{"https://x.test/a?b=2&api_key=secret"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := Curl(tc.spec)
			if err != nil {
				t.Fatalf("Curl: %v", err)
			}
			for _, want := range tc.wants {
				if !strings.Contains(cmd, want) {
					t.Errorf("the command does not hold %q:\n%s", want, cmd)
				}
			}
			if strings.Contains(cmd, "Authorization") {
				t.Errorf("an API key was sent as Authorization:\n%s", cmd)
			}
		})
	}
}

// The query a signed URL needs stays in its order and its encoding; the key
// is added after it, not in place of the way it was written.
func TestAPIKeyInQueryKeepsTheURLAsWritten(t *testing.T) {
	cmd, err := Curl(Spec{
		Method: "GET", URL: "https://x.test/a?z=1&a=two%20words",
		AuthType: model.AuthAPIKey, KeyName: "k", KeyValue: "v", KeyIn: model.APIKeyQuery,
	})
	if err != nil {
		t.Fatalf("Curl: %v", err)
	}
	if !strings.Contains(cmd, "https://x.test/a?z=1&a=two%20words&k=v") {
		t.Errorf("the query was rewritten:\n%s", cmd)
	}
}

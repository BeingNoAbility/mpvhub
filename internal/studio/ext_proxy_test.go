package studio

import "testing"

func TestIsSafeRPCEndpointRejectsPercentEncodingAndTraversal(t *testing.T) {
	for _, okPath := range []string{
		"/v1/ext/danmaku/tune",
		"/v1/ext/reviews/12345",
		"/v1/config/schema",
	} {
		if !isSafeRPCEndpoint(okPath) {
			t.Fatalf("expected valid RPC endpoint %q to be accepted", okPath)
		}
	}
	for _, badPath := range []string{
		"v1/ext/no-leading-slash",
		"/v1/ext/reviews/../config",
		"/v1/ext/reviews/%2e%2e/config",
		"/v1/ext/reviews/%252e%252e%252fconfig",
		"/v1/ext/reviews/123%2fextra",
		"/v1/ext/reviews?x=1",
		"/v1/ext/reviews#frag",
		"/v1/ext/reviews\r\nX-Injected: 1",
	} {
		if isSafeRPCEndpoint(badPath) {
			t.Fatalf("unsafe RPC endpoint %q MUST be rejected", badPath)
		}
	}
}

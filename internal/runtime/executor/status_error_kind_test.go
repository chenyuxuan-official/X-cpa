package executor

import (
	"net/http"
	"testing"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

// statusErr must keep satisfying the optional kind contract without changing
// any of its existing interfaces.
var _ cliproxyexecutor.ErrorKindProvider = statusErr{}

func TestStatusErrErrorKindSingleFlags(t *testing.T) {
	cases := []struct {
		name string
		err  statusErr
		want cliproxyexecutor.ErrorKind
	}{
		{"tos violation", statusErr{tosViolation: true}, cliproxyexecutor.ErrorKindCredentialQuota},
		{"credential scoped", statusErr{credentialScoped: true}, cliproxyexecutor.ErrorKindCredentialQuota},
		{"stream truncated", statusErr{streamTruncated: true}, cliproxyexecutor.ErrorKindStreamTruncated},
		{"transient rate limit", statusErr{transientRateLimit: true}, cliproxyexecutor.ErrorKindTransientRateLimit},
		{"transient transport", statusErr{transientTransport: true}, cliproxyexecutor.ErrorKindTransientTransport},
		{"request scoped", statusErr{requestScoped: true}, cliproxyexecutor.ErrorKindRequestScoped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.ErrorKind(); got != tc.want {
				t.Fatalf("ErrorKind() = %q, want %q", got, tc.want)
			}
			if got := cliproxyexecutor.ResolveErrorKind(tc.err); got != tc.want {
				t.Fatalf("cliproxyexecutor.ResolveErrorKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatusErrErrorKindCombinations(t *testing.T) {
	cases := []struct {
		name string
		err  statusErr
		want cliproxyexecutor.ErrorKind
	}{
		{
			"credential beats transient rate limit",
			statusErr{credentialScoped: true, transientRateLimit: true},
			cliproxyexecutor.ErrorKindCredentialQuota,
		},
		{
			"credential beats request scoped",
			statusErr{credentialScoped: true, requestScoped: true},
			cliproxyexecutor.ErrorKindCredentialQuota,
		},
		{
			"credential beats transient transport",
			statusErr{credentialScoped: true, transientTransport: true},
			cliproxyexecutor.ErrorKindCredentialQuota,
		},
		{
			"tos beats every other flag",
			statusErr{
				tosViolation:       true,
				credentialScoped:   true,
				streamTruncated:    true,
				transientRateLimit: true,
				transientTransport: true,
				requestScoped:      true,
			},
			cliproxyexecutor.ErrorKindCredentialQuota,
		},
		{
			"transient transport beats 502 status",
			statusErr{code: http.StatusBadGateway, msg: "upstream stream closed with zero output", transientTransport: true},
			cliproxyexecutor.ErrorKindTransientTransport,
		},
		{
			"transient rate limit beats 429 status",
			statusErr{code: http.StatusTooManyRequests, transientRateLimit: true},
			cliproxyexecutor.ErrorKindTransientRateLimit,
		},
		{
			"stream truncated beats 502 status",
			statusErr{code: http.StatusBadGateway, streamTruncated: true},
			cliproxyexecutor.ErrorKindStreamTruncated,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.ErrorKind(); got != tc.want {
				t.Fatalf("ErrorKind() = %q, want %q", got, tc.want)
			}
			if got := cliproxyexecutor.ResolveErrorKind(tc.err); got != tc.want {
				t.Fatalf("cliproxyexecutor.ResolveErrorKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatusErrErrorKindDefaults(t *testing.T) {
	cases := []struct {
		name        string
		err         statusErr
		wantKind    cliproxyexecutor.ErrorKind
		wantResolve cliproxyexecutor.ErrorKind
	}{
		{"plain error resolves from status 502", statusErr{code: http.StatusBadGateway, msg: "bad gateway"}, cliproxyexecutor.ErrorKindUnknown, cliproxyexecutor.ErrorKindTransientUpstream},
		{"plain error resolves from status 429", statusErr{code: http.StatusTooManyRequests}, cliproxyexecutor.ErrorKindUnknown, cliproxyexecutor.ErrorKindModelQuota},
		{"plain error resolves to unknown for 500", statusErr{code: http.StatusInternalServerError}, cliproxyexecutor.ErrorKindUnknown, cliproxyexecutor.ErrorKindUnknown},
		{"zero value", statusErr{}, cliproxyexecutor.ErrorKindUnknown, cliproxyexecutor.ErrorKindUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.ErrorKind(); got != tc.wantKind {
				t.Fatalf("ErrorKind() = %q, want %q", got, tc.wantKind)
			}
			if got := cliproxyexecutor.ResolveErrorKind(tc.err); got != tc.wantResolve {
				t.Fatalf("cliproxyexecutor.ResolveErrorKind() = %q, want %q", got, tc.wantResolve)
			}
		})
	}
}

// TestStatusErrErrorKindKeepsMessage guards the contract that adding a kind
// never rewrites the error text.
func TestStatusErrErrorKindKeepsMessage(t *testing.T) {
	errs := []statusErr{
		{code: http.StatusBadGateway, msg: "upstream stream closed with zero output", transientTransport: true},
		{code: http.StatusTooManyRequests, msg: "rate limited"},
		{code: http.StatusForbidden, msg: "tos", tosViolation: true},
	}
	for _, err := range errs {
		before := err.Error()
		_ = err.ErrorKind()
		_ = cliproxyexecutor.ResolveErrorKind(err)
		if after := err.Error(); after != before {
			t.Fatalf("message changed: %q -> %q", before, after)
		}
	}
}

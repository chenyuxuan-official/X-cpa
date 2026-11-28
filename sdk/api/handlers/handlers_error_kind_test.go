package handlers

import (
	"context"
	"net/http"
	"testing"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

// kindFallbackError carries only a kind (and optionally a status/code) to
// exercise the handler fallback without depending on executor internals.
type kindFallbackError struct {
	kind   cliproxyexecutor.ErrorKind
	status int
	code   string
	msg    string
}

func (e kindFallbackError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "kind fallback error"
}

func (e kindFallbackError) ErrorKind() cliproxyexecutor.ErrorKind { return e.kind }

func (e kindFallbackError) StatusCode() int { return e.status }

func (e kindFallbackError) ErrorCode() string { return e.code }

type directKindError struct {
	kindFallbackError
	body []byte
}

func (e directKindError) DirectResponse() bool { return true }

func (e directKindError) ResponseBody() []byte { return e.body }

type headerKindError struct{ kindFallbackError }

func (e headerKindError) Headers() http.Header {
	return http.Header{"Retry-After": []string{"7"}}
}

func TestKindFallbackStatusMapping(t *testing.T) {
	cases := []struct {
		kind cliproxyexecutor.ErrorKind
		want int
	}{
		{cliproxyexecutor.ErrorKindCredentialQuota, http.StatusTooManyRequests},
		{cliproxyexecutor.ErrorKindTransientRateLimit, http.StatusTooManyRequests},
		{cliproxyexecutor.ErrorKindModelQuota, http.StatusTooManyRequests},
		{cliproxyexecutor.ErrorKindStreamTruncated, http.StatusBadGateway},
		{cliproxyexecutor.ErrorKindTransientTransport, http.StatusBadGateway},
		{cliproxyexecutor.ErrorKindModelNotFound, http.StatusNotFound},
		{cliproxyexecutor.ErrorKindNotImplemented, http.StatusNotImplemented},
		{cliproxyexecutor.ErrorKindTransientUpstream, http.StatusBadGateway},
		{cliproxyexecutor.ErrorKindRequestScoped, http.StatusBadRequest},
		{cliproxyexecutor.ErrorKindConnectionLifecycle, 499},
		{cliproxyexecutor.ErrorKindUnknown, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(string(tc.kind), func(t *testing.T) {
			err := kindFallbackError{kind: tc.kind}
			if got := executionErrorMessage(err).StatusCode; got != tc.want {
				t.Fatalf("executionErrorMessage status = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestExecutionErrorMessageForTransportKeepsWebSocketStatuses locks the transport
// boundary: the shared stream pipeline must keep historical statuses for
// WebSocket contexts while HTTP contexts gain the kind fallback.
func TestExecutionErrorMessageForTransportKeepsWebSocketStatuses(t *testing.T) {
	cases := []struct {
		name string
		kind cliproxyexecutor.ErrorKind
		http int
		wsc  int
	}{
		{"request scoped", cliproxyexecutor.ErrorKindRequestScoped, http.StatusBadRequest, http.StatusInternalServerError},
		{"connection lifecycle", cliproxyexecutor.ErrorKindConnectionLifecycle, 499, http.StatusInternalServerError},
		{"credential quota", cliproxyexecutor.ErrorKindCredentialQuota, http.StatusTooManyRequests, http.StatusInternalServerError},
		{"transient upstream", cliproxyexecutor.ErrorKindTransientUpstream, http.StatusBadGateway, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := kindFallbackError{kind: tc.kind}
			if got := executionErrorMessageForTransport(context.Background(), err).StatusCode; got != tc.http {
				t.Fatalf("HTTP transport status = %d, want %d", got, tc.http)
			}
			if got := executionErrorMessageForTransport(WithLegacyErrorStatuses(context.Background()), err).StatusCode; got != tc.wsc {
				t.Fatalf("legacy transport status = %d, want %d", got, tc.wsc)
			}
			if got := ExecutionErrorMessage(err).StatusCode; got != tc.wsc {
				t.Fatalf("exported converter status = %d, want %d", got, tc.wsc)
			}
		})
	}
}

// TestKindFallbackRespectsExplicitStatus locks the StatusCode-first rule and the
// TOS compatibility mapping: a TOS error keeps its 403 even though its kind is
// credential_quota.
func TestKindFallbackRespectsExplicitStatus(t *testing.T) {
	cases := []struct {
		name string
		err  kindFallbackError
		want int
	}{
		{"explicit status beats kind", kindFallbackError{kind: cliproxyexecutor.ErrorKindCredentialQuota, status: http.StatusTeapot}, http.StatusTeapot},
		{"tos keeps forbidden", kindFallbackError{kind: cliproxyexecutor.ErrorKindCredentialQuota, status: http.StatusForbidden, code: "tos_violation"}, http.StatusForbidden},
		{"credential 429 stays 429", kindFallbackError{kind: cliproxyexecutor.ErrorKindCredentialQuota, status: http.StatusTooManyRequests, code: "credential_quota"}, http.StatusTooManyRequests},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := executionErrorMessage(tc.err).StatusCode; got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestKindFallbackLeavesPlainErrorsAlone verifies errors without a kind or an
// explicit status keep the historical 500 default, and client cancellation
// keeps its 499 mapping.
func TestKindFallbackLeavesPlainErrorsAlone(t *testing.T) {
	if got := executionErrorMessage(kindFallbackError{}).StatusCode; got != http.StatusInternalServerError {
		t.Fatalf("plain error status = %d, want 500", got)
	}
	if got := executionErrorMessage(context.Canceled).StatusCode; got != 499 {
		t.Fatalf("context.Canceled status = %d, want 499", got)
	}
	if got := statusFromError(kindFallbackError{}); got != 0 {
		t.Fatalf("statusFromError(plain) = %d, want 0", got)
	}
}

// TestKindFallbackDirectResponseUntouched verifies a trusted direct response is
// not re-mapped by the kind fallback.
func TestKindFallbackDirectResponseUntouched(t *testing.T) {
	err := directKindError{
		kindFallbackError: kindFallbackError{kind: cliproxyexecutor.ErrorKindCredentialQuota},
		body:              []byte(`{"error":"upstream"}`),
	}
	msg := executionErrorMessage(err)
	if msg.StatusCode != http.StatusInternalServerError {
		t.Fatalf("direct response status = %d, want 500 (no kind fallback)", msg.StatusCode)
	}
	if !msg.DirectResponse {
		t.Fatal("DirectResponse flag lost")
	}
	if string(msg.Body) != `{"error":"upstream"}` {
		t.Fatalf("direct body changed: %s", msg.Body)
	}
}

// TestKindFallbackPreservesHeadersAndMessage verifies Retry-After passthrough
// and byte-identical error text on the fallback path.
func TestKindFallbackPreservesHeadersAndMessage(t *testing.T) {
	err := headerKindError{kindFallbackError{
		kind: cliproxyexecutor.ErrorKindStreamTruncated,
		msg:  "upstream stream closed before terminal frame",
	}}
	msg := executionErrorMessage(err)
	if msg.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", msg.StatusCode)
	}
	if got := msg.Addon.Get("Retry-After"); got != "7" {
		t.Fatalf("Retry-After = %q, want 7", got)
	}
	if msg.Error.Error() != "upstream stream closed before terminal frame" {
		t.Fatalf("message changed: %q", msg.Error.Error())
	}
}

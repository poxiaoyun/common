package errors

import (
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"testing"
)

func TestStatusDetailsJSONRoundTrip(t *testing.T) {
	orig := NewUnprocessable("validation failed", StatusCause{
		Type:    "OUT_OF_RANGE",
		Field:   "cols",
		Message: "must be between 2 and 500",
	}).
		WithDomain("edge.xiaoshiai.cn").
		WithMetadata("min", "2").
		WithMetadata("max", "500").
		WithRetryAfter(3)

	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded Status
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(&decoded, orig) {
		t.Fatalf("roundtrip mismatch:\n got: %#v\nwant: %#v", &decoded, orig)
	}
}

func TestAdditiveConstructorsAndBackwardCompat(t *testing.T) {
	if s := NewTooManyRequests("slow down", 5); s.Code != http.StatusTooManyRequests || s.Details == nil || s.Details.RetryAfterSeconds != 5 {
		t.Fatalf("NewTooManyRequests = %#v", s)
	}
	if s := NewTooManyRequests("slow down", 0); s.Details != nil {
		t.Fatalf("NewTooManyRequests(0) unexpectedly allocated Details: %#v", s.Details)
	}
	if s := NewPreconditionFailed("ETAG_MISMATCH", "stale etag"); !IsPreconditionFailed(s) || s.Reason != "ETAG_MISMATCH" {
		t.Fatalf("NewPreconditionFailed = %#v", s)
	}
	if s := NewGatewayTimeout("upstream timed out"); !IsCode(s, http.StatusGatewayTimeout) || s.Reason != StatusReasonGatewayTimeout {
		t.Fatalf("NewGatewayTimeout = %#v", s)
	}
}

func TestStatusNilReceiverAndRetryAfterClamp(t *testing.T) {
	var nilStatus *Status
	if nilStatus.Error() != "" ||
		nilStatus.WithDomain("d") != nil ||
		nilStatus.WithMetadata("k", "v") != nil ||
		nilStatus.WithCause("f", "t", "m") != nil ||
		nilStatus.WithRetryAfter(5) != nil {
		t.Fatal("nil receiver helpers must remain safe")
	}
	if math.MaxInt > math.MaxInt32 {
		over := int64(math.MaxInt32) + 100
		if s := NewTooManyRequests("slow down", int(over)); s.Details == nil || s.Details.RetryAfterSeconds != math.MaxInt32 {
			t.Fatalf("clamped RetryAfterSeconds = %#v, want %d", s.Details, math.MaxInt32)
		}
		if s := NewTooManyRequests("slow down", 0).WithRetryAfter(int(over)); s.Details == nil || s.Details.RetryAfterSeconds != math.MaxInt32 {
			t.Fatalf("WithRetryAfter clamp = %#v, want %d", s.Details, math.MaxInt32)
		}
	}
	backing := make([]StatusCause, 1, 4)
	backing[0] = StatusCause{Field: "a"}
	st := &Status{Details: &StatusDetails{Causes: backing}}
	st.WithCause("b", "INVALID", "bad")
	if backing[:2][1].Field != "" {
		t.Fatalf("WithCause mutated caller backing array: %#v", backing[:2])
	}
}

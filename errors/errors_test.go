package errors

import (
	"encoding/json"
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

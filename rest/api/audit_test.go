package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"xiaoshiai.cn/common/httpclient"
	"xiaoshiai.cn/common/rest/api"
)

func TestSimpleAuditorRecordsSubjectAndActor(t *testing.T) {
	authentication := api.Authentication{
		Subject: api.Subject{Type: "iam.user", ID: "user", Name: "Alice", Groups: []string{"developers"}},
		Actor:   &api.Subject{Type: "iam.workload", ID: "worker", Name: "Worker"},
	}
	request := httptest.NewRequest(http.MethodGet, "/instances/one", nil)
	request = request.WithContext(api.WithAuthentication(request.Context(), authentication))
	audit := &api.AuditLog{}
	(&api.SimpleAuditor{}).OnResponse(httptest.NewRecorder(), request, audit)

	if audit.Subject.Type != "iam.user" || audit.Subject.ID != "user" || audit.Actor == nil ||
		audit.Actor.Type != "iam.workload" || audit.Actor.ID != "worker" {
		t.Fatalf("audit identity = subject %#v, actor %#v", audit.Subject, audit.Actor)
	}
}

func TestDefaultAuditFiltersBeforeWebhook(t *testing.T) {
	for _, test := range []struct {
		method string
		want   int32
	}{
		{http.MethodGet, 0}, {http.MethodHead, 0}, {http.MethodOptions, 0},
		{http.MethodPost, 1}, {http.MethodPut, 1}, {http.MethodPatch, 1}, {http.MethodDelete, 1},
	} {
		t.Run(test.method, func(t *testing.T) {
			var calls atomic.Int32
			webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var event api.AuditLog
				if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
					t.Error(err)
				}
				if event.Request.Method != test.method {
					t.Errorf("audit method = %q, want %q", event.Request.Method, test.method)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(webhook.Close)
			sink, err := api.NewWebhookAuditSink(&api.WebhookAuditSinkOptions{
				Options: httpclient.Options{Server: webhook.URL},
			})
			if err != nil {
				t.Fatal(err)
			}
			filter := api.NewSimpleAuditFilter(sink, api.NewDefaultAuditOptions())
			const payload = `{"name":"item"}`
			request := httptest.NewRequest(test.method, "/items", strings.NewReader(payload))
			request.Header.Set("Content-Type", "application/json")
			body := request.Body
			response := httptest.NewRecorder()
			handled := false
			filter.Process(response, request, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handled = true
				if test.want == 0 && (w != response || r.Body != body) {
					t.Error("excluded request was wrapped for audit capture")
				}
				data, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != payload {
					t.Fatalf("handler body = %q", data)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			if !handled || response.Code != http.StatusNoContent {
				t.Fatalf("handled = %v, status = %d", handled, response.Code)
			}
			if calls.Load() != test.want {
				t.Fatalf("webhook calls = %d, want %d", calls.Load(), test.want)
			}
		})
	}
}

type auditRecorder struct{ events []*api.AuditLog }

func TestCustomAuditFilterHonorsCollectionPolicy(t *testing.T) {
	for _, test := range []struct {
		name, method string
		excluded     []string
		want         int
	}{
		{"read", http.MethodHead, nil, 0},
		{"write", http.MethodPost, nil, 1},
		{"excluded_path", http.MethodPost, []string{"/items"}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := api.NewDefaultAuditOptions()
			options.WhiteList = test.excluded
			sink := &auditRecorder{}
			filter := api.NewAuditFilter(&api.SimpleAuditor{Options: options}, sink)
			response := httptest.NewRecorder()
			filter.Process(response, httptest.NewRequest(test.method, "/items", nil),
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
			if response.Code != http.StatusNoContent || len(sink.events) != test.want {
				t.Fatalf("status = %d, audit events = %d, want %d", response.Code, len(sink.events), test.want)
			}
		})
	}
}

func (s *auditRecorder) Save(event *api.AuditLog) error {
	s.events = append(s.events, event)
	return nil
}

func TestAuditMethodSelectionOverride(t *testing.T) {
	for _, test := range []struct {
		name    string
		methods []string
	}{
		{"explicit_read", []string{http.MethodHead}},
		{"all_methods", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := api.NewDefaultAuditOptions()
			options.RecordStatusMethods = test.methods
			sink := &auditRecorder{}
			filter := api.NewSimpleAuditFilter(sink, options)
			filter.Process(httptest.NewRecorder(), httptest.NewRequest(http.MethodHead, "/items", nil),
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
			if len(sink.events) != 1 || sink.events[0].Request.Method != http.MethodHead {
				t.Fatalf("explicit HEAD audit = %+v", sink.events)
			}
		})
	}
}

func TestSimpleAuditorRequestIDResponseHeader(t *testing.T) {
	for _, test := range []struct {
		name      string
		method    string
		requestID string
		status    int
		audited   bool
	}{
		{"incoming_id_success", http.MethodPost, "req-from-client", http.StatusOK, true},
		{"generated_id_success", http.MethodPost, "", http.StatusCreated, true},
		{"incoming_id_auth_rejected", http.MethodPost, "req-auth-denied", http.StatusForbidden, true},
		{"generated_id_validation_failed", http.MethodPut, "", http.StatusUnprocessableEntity, true},
		{"incoming_id_business_error", http.MethodDelete, "req-conflict", http.StatusConflict, true},
		{"incoming_id_unaudited_method", http.MethodGet, "req-get", http.StatusOK, false},
		{"generated_id_unaudited_method", http.MethodGet, "", http.StatusUnauthorized, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			sink := &auditRecorder{}
			filter := api.NewSimpleAuditFilter(sink, api.NewDefaultAuditOptions())
			request := httptest.NewRequest(test.method, "/items", nil)
			if test.requestID != "" {
				request.Header.Set(api.RequestIDHeader, test.requestID)
			}
			response := httptest.NewRecorder()
			filter.Process(response, request, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
			}))

			got := response.Header().Get(api.RequestIDHeader)
			if test.requestID != "" && got != test.requestID {
				t.Fatalf("response %s = %q, want %q", api.RequestIDHeader, got, test.requestID)
			}
			if got == "" {
				t.Fatalf("response %s is empty", api.RequestIDHeader)
			}
			if request.Header.Get(api.RequestIDHeader) != got {
				t.Fatalf("request %s = %q, response %q", api.RequestIDHeader, request.Header.Get(api.RequestIDHeader), got)
			}
			if test.audited {
				if len(sink.events) != 1 || sink.events[0].RequestID != got {
					t.Fatalf("audit events = %+v, want one event with request ID %q", sink.events, got)
				}
			} else if len(sink.events) != 0 {
				t.Fatalf("audit events = %d, want 0", len(sink.events))
			}
		})
	}
}

func TestCORSFilterExposesRequestID(t *testing.T) {
	sink := &auditRecorder{}
	filters := api.Filters{
		api.NewCORSFilter(),
		api.NewSimpleAuditFilter(sink, api.NewDefaultAuditOptions()),
	}
	request := httptest.NewRequest(http.MethodPost, "/items", nil)
	request.Header.Set("Origin", "https://console.example.com")
	response := httptest.NewRecorder()
	filters.Process(response, request, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))

	if got := response.Header().Get("Access-Control-Expose-Headers"); !strings.Contains(got, api.RequestIDHeader) {
		t.Fatalf("Access-Control-Expose-Headers = %q, want it to contain %s", got, api.RequestIDHeader)
	}
	requestID := response.Header().Get(api.RequestIDHeader)
	if requestID == "" || request.Header.Get(api.RequestIDHeader) != requestID {
		t.Fatalf("response request ID = %q, request header = %q", requestID, request.Header.Get(api.RequestIDHeader))
	}
	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

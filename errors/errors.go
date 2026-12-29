package errors

import (
	"errors"
	"fmt"
	"math"
	"net/http"
)

const (
	StatusSuccess = "Success"
	StatusFailure = "Failure"
)

const (
	StatusReasonUnknown               StatusReason = "Unknown"
	StatusReasonNotFound              StatusReason = "NotFound"
	StatusReasonAlreadyExists         StatusReason = "AlreadyExists"
	StatusReasonInvalid               StatusReason = "Invalid"
	StatusReasonUnauthorized          StatusReason = "Unauthorized"
	StatusReasonForbidden             StatusReason = "Forbidden"
	StatusReasonConflict              StatusReason = "Conflict"
	StatusReasonBadRequest            StatusReason = "BadRequest"
	StatusReasonPreconditionFailed    StatusReason = "PreconditionFailed"
	StatusReasonInternalError         StatusReason = "InternalError"
	StatusReasonNotImplemented        StatusReason = "NotImplemented"
	StatusReasonUnsupported           StatusReason = "Unsupported"
	StatusReasonTooManyRequests       StatusReason = "TooManyRequests"
	StatusReasonRequestEntityTooLarge StatusReason = "RequestEntityTooLarge"
	StatusReasonResourceExpired       StatusReason = "ResourceExpired"
	StatusReasonServiceUnavailable    StatusReason = "ServiceUnavailable"
	StatusReasonGatewayTimeout        StatusReason = "GatewayTimeout"
)

type StatusReason string

// StatusCause provides structured field-level or sub-operation failure context.
type StatusCause struct {
	Type    string `json:"reason,omitempty"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message,omitempty"`
}

// StatusDetails carries optional machine-readable error metadata aligned with
// Kubernetes StatusDetails and AIP-193 ErrorInfo / BadRequest / RetryInfo.
type StatusDetails struct {
	Domain            string            `json:"domain,omitempty"`
	Metadata          map[string]string `json:"metadata,omitempty"`
	Causes            []StatusCause     `json:"causes,omitempty"`
	RetryAfterSeconds int32             `json:"retryAfterSeconds,omitempty"`
}

type Status struct {
	// Status of the operation.
	// One of: "Success" or "Failure".
	// More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	// +optional
	Status string `json:"status,omitempty"`
	// Suggested HTTP return code for this status, 0 if not set.
	// +optional
	Code int32 `json:"code,omitempty"`
	// A human-readable description of the status of this operation.
	// +optional
	Message string `json:"message,omitempty"`
	// A machine-readable description of why this operation is in the
	// "Failure" status. If this value is empty there
	// is no information available. A Reason clarifies an HTTP status
	// code but does not override it.
	// +optional
	Reason StatusReason `json:"reason,omitempty"`
	// Extended structured details for machine-readable error recovery.
	// +optional
	Details *StatusDetails `json:"details,omitempty"`
}

func (s *Status) Error() string {
	if s == nil {
		return ""
	}
	return s.Message
}

func (s *Status) ensureDetails() *StatusDetails {
	if s.Details == nil {
		s.Details = &StatusDetails{}
	}
	return s.Details
}

func clampRetryAfterSeconds(seconds int) int32 {
	return int32(min(seconds, math.MaxInt32))
}

// WithDomain sets Details.Domain (e.g. "edge.xiaoshiai.cn") and returns s.
func (s *Status) WithDomain(domain string) *Status {
	if s == nil {
		return nil
	}
	if domain != "" {
		s.ensureDetails().Domain = domain
	}
	return s
}

// WithMetadata attaches a key/value pair on Details.Metadata and returns s.
func (s *Status) WithMetadata(key, value string) *Status {
	if s == nil {
		return nil
	}
	if key == "" {
		return s
	}
	d := s.ensureDetails()
	if d.Metadata == nil {
		d.Metadata = map[string]string{}
	}
	d.Metadata[key] = value
	return s
}

// WithCause appends a structured cause / field violation on Details.Causes and returns s.
func (s *Status) WithCause(field, causeType, message string) *Status {
	if s == nil {
		return nil
	}
	d := s.ensureDetails()
	next := make([]StatusCause, len(d.Causes)+1)
	copy(next, d.Causes)
	next[len(d.Causes)] = StatusCause{
		Type:    causeType,
		Field:   field,
		Message: message,
	}
	d.Causes = next
	return s
}

// WithRetryAfter sets Details.RetryAfterSeconds and returns s.
func (s *Status) WithRetryAfter(seconds int) *Status {
	if s == nil {
		return nil
	}
	if seconds > 0 {
		s.ensureDetails().RetryAfterSeconds = clampRetryAfterSeconds(seconds)
	}
	return s
}

func NewOK() *Status {
	return &Status{Status: StatusSuccess, Code: http.StatusOK, Reason: StatusReasonUnknown, Message: "OK"}
}

func NewAlreadyExists(resource, name string) *Status {
	message := fmt.Sprintf("%s %q already exists", resource, name)
	return &Status{Status: StatusFailure, Code: http.StatusConflict, Reason: StatusReasonAlreadyExists, Message: message}
}

func NewNotFound(resource, name string) *Status {
	message := fmt.Sprintf("%s %q not found", resource, name)
	return &Status{Status: StatusFailure, Code: http.StatusNotFound, Reason: StatusReasonNotFound, Message: message}
}

func NewUnauthorized(reason string) *Status {
	message := reason
	if len(message) == 0 {
		message = "not authorized"
	}
	return &Status{Status: StatusFailure, Code: http.StatusUnauthorized, Reason: StatusReasonUnauthorized, Message: message}
}

func NewForbidden(err error) *Status {
	return &Status{Status: StatusFailure, Code: http.StatusForbidden, Reason: StatusReasonForbidden, Message: fmt.Sprintf("forbidden: %v", err)}
}

func NewBadRequest(reason string) *Status {
	return &Status{Status: StatusFailure, Code: http.StatusBadRequest, Reason: StatusReasonBadRequest, Message: reason}
}

func NewInvalid(resource, name string, err error) *Status {
	message := fmt.Sprintf("invalid %s %q: %v", resource, name, err)
	return &Status{Status: StatusFailure, Code: http.StatusBadRequest, Reason: StatusReasonInvalid, Message: message}
}

func NewUnprocessable(message string, causes ...StatusCause) *Status {
	s := &Status{Status: StatusFailure, Code: http.StatusUnprocessableEntity, Reason: StatusReasonInvalid, Message: message}
	if len(causes) > 0 {
		s.Details = &StatusDetails{Causes: append([]StatusCause(nil), causes...)}
	}
	return s
}

func NewConflict(resource, name string, err error) *Status {
	message := fmt.Sprintf("Operation cannot be fulfilled on %s %q: %v", resource, name, err)
	return &Status{Status: StatusFailure, Code: http.StatusConflict, Reason: StatusReasonConflict, Message: message}
}

func NewPreconditionFailed(reason StatusReason, message string) *Status {
	if reason == "" {
		reason = StatusReasonPreconditionFailed
	}
	return &Status{Status: StatusFailure, Code: http.StatusPreconditionFailed, Reason: reason, Message: message}
}

func NewTooManyRequests(message string, retryAfterSeconds int) *Status {
	s := &Status{Status: StatusFailure, Code: http.StatusTooManyRequests, Reason: StatusReasonTooManyRequests, Message: message}
	if retryAfterSeconds > 0 {
		s.Details = &StatusDetails{RetryAfterSeconds: clampRetryAfterSeconds(retryAfterSeconds)}
	}
	return s
}

func NewRequestEntityTooLarge(reason string) *Status {
	message := fmt.Sprintf("Request entity too large: %s", reason)
	return &Status{Status: StatusFailure, Code: http.StatusRequestEntityTooLarge, Reason: StatusReasonRequestEntityTooLarge, Message: message}
}

func NewNotImplemented(reason string) *Status {
	return &Status{Status: StatusFailure, Code: http.StatusNotImplemented, Reason: StatusReasonNotImplemented, Message: reason}
}

func NewUnsupported(reason string) *Status {
	return &Status{Status: StatusFailure, Code: http.StatusNotImplemented, Reason: StatusReasonUnsupported, Message: reason}
}

func NewInternalError(err error) *Status {
	message := fmt.Sprintf("Internal error occurred: %v", err)
	return &Status{Status: StatusFailure, Code: http.StatusInternalServerError, Reason: StatusReasonInternalError, Message: message}
}

func NewRequestEntityTooLargeError(reason string) *Status {
	message := fmt.Sprintf("Request entity too large: %s", reason)
	return &Status{Status: StatusFailure, Code: http.StatusRequestEntityTooLarge, Reason: StatusReasonRequestEntityTooLarge, Message: message}
}

func NewResourceExpired(resource, msaage string) *Status {
	if resource == "" {
		return &Status{Status: StatusFailure, Code: http.StatusGone, Reason: StatusReasonResourceExpired, Message: msaage}
	}
	message := fmt.Sprintf("%s is expired: %v", resource, msaage)
	return &Status{Status: StatusFailure, Code: http.StatusGone, Reason: StatusReasonResourceExpired, Message: message}
}

func NewServiceUnavailable(reason string) *Status {
	return &Status{Status: StatusFailure, Code: http.StatusServiceUnavailable, Reason: StatusReasonServiceUnavailable, Message: reason}
}

func NewGatewayTimeout(reason string) *Status {
	return &Status{Status: StatusFailure, Code: http.StatusGatewayTimeout, Reason: StatusReasonGatewayTimeout, Message: reason}
}

func NewCustomError(code int, reason StatusReason, message string) *Status {
	return &Status{Status: StatusFailure, Code: int32(code), Reason: reason, Message: message}
}

// IsNotFound is a widely useful helper function to test if an error is a not found error.
// It not only checks for errors returned by [StatusReasonNotFound], but also checks for
// standard [http.StatusNotFound] status code for compatibility with other error types.
func IsNotFound(err error) bool {
	return ReasonForError(err) == StatusReasonNotFound || IsCode(err, http.StatusNotFound)
}

func IsAlreadyExists(err error) bool {
	return ReasonForError(err) == StatusReasonAlreadyExists
}

func IsConflict(err error) bool {
	return ReasonForError(err) == StatusReasonConflict
}

func IsPreconditionFailed(err error) bool {
	return ReasonForError(err) == StatusReasonPreconditionFailed || IsCode(err, http.StatusPreconditionFailed)
}

func IsForbidden(err error) bool {
	return ReasonForError(err) == StatusReasonForbidden || IsCode(err, http.StatusForbidden)
}

// IsUnsupported reports whether err says that an optional capability is not supported.
func IsUnsupported(err error) bool {
	return ReasonForError(err) == StatusReasonUnsupported
}

// IsResourceExpired reports whether a requested history version is no longer available.
func IsResourceExpired(err error) bool {
	return ReasonForError(err) == StatusReasonResourceExpired
}

func ReasonForError(err error) StatusReason {
	if status, ok := err.(*Status); ok || errors.As(err, &status) {
		return status.Reason
	}
	return StatusReasonUnknown
}

func IgnoreNotFound(err error) error {
	if IsNotFound(err) {
		return nil
	}
	return err
}

func IgnoreAlreadyExists(err error) error {
	if IsAlreadyExists(err) {
		return nil
	}
	return err
}

func IsUnauthorized(err error) bool {
	return ReasonForError(err) == StatusReasonUnauthorized
}

// IsCode checks if the given error has the specified HTTP status code.
func IsCode(err error, code int) bool {
	if status, ok := err.(*Status); ok || errors.As(err, &status) {
		return int(status.Code) == code
	}
	return false
}

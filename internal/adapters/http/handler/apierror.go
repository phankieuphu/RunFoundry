package handler

import (
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"

	"runfoundry/internal/domain/entity"
)

// apiErrorJSON is the error envelope of the model, preference and
// supervision endpoints: a message and a stable machine-readable code.
type apiErrorJSON struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	// Details lists policy validation findings for INVALID_POLICY and
	// UNSAFE_EXPRESSION; omitted otherwise.
	Details []entity.PolicyIssue `json:"details,omitempty"`
}

// Error codes of the shared API contract.
const (
	codeInvalidRequest      = "INVALID_REQUEST"
	codeUnauthorized        = "UNAUTHORIZED"
	codeForbidden           = "FORBIDDEN"
	codeRunNotFound         = "RUN_NOT_FOUND"
	codeChatNotFound        = "CHAT_NOT_FOUND"
	codeRunNotEligible      = "RUN_NOT_ELIGIBLE"
	codeStaleRevision       = "STALE_REVISION"
	codeInvalidModel        = "INVALID_MODEL"
	codeModelUnavailable    = "MODEL_UNAVAILABLE"
	codeModelIncompatible   = "MODEL_INCOMPATIBLE"
	codeProviderUnavailable = "PROVIDER_UNAVAILABLE"
	codeInternal            = "INTERNAL_ERROR"
	codeActionForbidden     = "ACTION_FORBIDDEN"
	codeInvalidTransition   = "INVALID_TRANSITION"
	codeIdempotency         = "IDEMPOTENCY_CONFLICT"
	codeInvalidPolicy       = "INVALID_POLICY"
	codeUnsafeExpression    = "UNSAFE_EXPRESSION"
	codeSupervisionNotFound = "SUPERVISION_NOT_FOUND"

	codeInvalidCredentials = "INVALID_CREDENTIALS"
	codeSessionExpired     = "SESSION_EXPIRED"
	codeCSRFInvalid        = "CSRF_INVALID"
	codeUserNotFound       = "USER_NOT_FOUND"
	codeUsernameExists     = "USERNAME_EXISTS"
	codeLastAdminRequired  = "LAST_ADMIN_REQUIRED"
	codeInvalidRole        = "INVALID_ROLE"
	codeInvalidTokenScope  = "INVALID_TOKEN_SCOPE"
	codeAuthRateLimited    = "AUTH_RATE_LIMITED"
	codeAuthUnavailable    = "AUTH_UNAVAILABLE"
)

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiErrorJSON{Error: message, Code: code})
}

// apiError maps a domain error to a status and code. Unexpected errors are
// logged and reported without detail, so nothing internal leaks.
func apiError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, codeInternal
	var details []entity.PolicyIssue
	var policyErr *entity.PolicyError
	if errors.As(err, &policyErr) {
		details = policyErr.Issues
	}
	if limited, ok := asRateLimit(err); ok {
		rateLimited(w, limited)
		return
	}
	switch {
	case errors.Is(err, entity.ErrInvalidCredentials):
		status, code = http.StatusUnauthorized, codeInvalidCredentials
	case errors.Is(err, entity.ErrSessionExpired):
		status, code = http.StatusUnauthorized, codeSessionExpired
	case errors.Is(err, entity.ErrCSRFInvalid):
		status, code = http.StatusForbidden, codeCSRFInvalid
	case errors.Is(err, entity.ErrUserNotFound):
		status, code = http.StatusNotFound, codeUserNotFound
	case errors.Is(err, entity.ErrUsernameExists):
		status, code = http.StatusConflict, codeUsernameExists
	case errors.Is(err, entity.ErrLastAdmin):
		status, code = http.StatusConflict, codeLastAdminRequired
	case errors.Is(err, entity.ErrBootstrapRefused):
		status, code = http.StatusConflict, codeInvalidRequest
	case errors.Is(err, entity.ErrInvalidRole):
		status, code = http.StatusUnprocessableEntity, codeInvalidRole
	case errors.Is(err, entity.ErrInvalidTokenScope):
		status, code = http.StatusUnprocessableEntity, codeInvalidTokenScope
	case errors.Is(err, entity.ErrSetupTokenInvalid):
		status, code = http.StatusBadRequest, codeInvalidRequest
	case errors.Is(err, entity.ErrAuthUnavailable):
		status, code = http.StatusServiceUnavailable, codeAuthUnavailable
	case errors.Is(err, entity.ErrUnsafeExpression):
		status, code = http.StatusUnprocessableEntity, codeUnsafeExpression
	case errors.Is(err, entity.ErrInvalidPolicy):
		status, code = http.StatusUnprocessableEntity, codeInvalidPolicy
	case errors.Is(err, entity.ErrActionForbidden):
		status, code = http.StatusForbidden, codeActionForbidden
	case errors.Is(err, entity.ErrInvalidTransition):
		status, code = http.StatusConflict, codeInvalidTransition
	case errors.Is(err, entity.ErrIdempotencyConflict):
		status, code = http.StatusConflict, codeIdempotency
	case errors.Is(err, entity.ErrExecutionNotFound), errors.Is(err, entity.ErrSupervisionConfigNotFound):
		status, code = http.StatusNotFound, codeSupervisionNotFound
	case errors.Is(err, entity.ErrChatNotFound):
		status, code = http.StatusNotFound, codeChatNotFound
	case errors.Is(err, entity.ErrUnauthenticated):
		status, code = http.StatusUnauthorized, codeUnauthorized
	case errors.Is(err, entity.ErrForbidden):
		status, code = http.StatusForbidden, codeForbidden
	case errors.Is(err, entity.ErrNotFound):
		status, code = http.StatusNotFound, codeRunNotFound
	case errors.Is(err, entity.ErrStaleRevision):
		status, code = http.StatusConflict, codeStaleRevision
	case errors.Is(err, entity.ErrRunNotEligible), errors.Is(err, entity.ErrState), errors.Is(err, entity.ErrBusy):
		status, code = http.StatusConflict, codeRunNotEligible
	case errors.Is(err, entity.ErrInvalidModel):
		status, code = http.StatusUnprocessableEntity, codeInvalidModel
	case errors.Is(err, entity.ErrModelUnavailable):
		status, code = http.StatusUnprocessableEntity, codeModelUnavailable
	case errors.Is(err, entity.ErrModelIncompatible):
		status, code = http.StatusUnprocessableEntity, codeModelIncompatible
	case errors.Is(err, entity.ErrProviderUnavailable):
		status, code = http.StatusServiceUnavailable, codeProviderUnavailable
	case errors.Is(err, entity.ErrInvalid):
		status, code = http.StatusBadRequest, codeInvalidRequest
	}
	message := err.Error()
	if code == codeUnauthorized {
		message = "sign in first: run `runfoundry open` in a terminal and open the link it prints (or send the API's bearer token)"
	}
	if code == codeAuthUnavailable {
		log.Print(err)
		message = entity.ErrAuthUnavailable.Error()
	}
	if code == codeInternal {
		log.Print(err)
		message = "unexpected server error"
	}
	writeJSON(w, status, apiErrorJSON{Error: message, Code: code, Details: details})
}

// isModelError reports whether err is about the chosen model.
func isModelError(err error) bool {
	return errors.Is(err, entity.ErrInvalidModel) || errors.Is(err, entity.ErrModelUnavailable) ||
		errors.Is(err, entity.ErrModelIncompatible) || errors.Is(err, entity.ErrUnauthenticated)
}

// decodeAPIJSON is decodeJSON with coded errors. An empty body decodes as
// {} when allowEmpty is set.
func decodeAPIJSON(w http.ResponseWriter, r *http.Request, value any, allowEmpty bool) bool {
	if allowEmpty && r.ContentLength == 0 {
		return true
	}
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, codeInvalidRequest, "send the request as application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, codeInvalidRequest, "request body is too large")
		} else {
			writeAPIError(w, http.StatusBadRequest, codeInvalidRequest, "invalid JSON body")
		}
		return false
	}
	return true
}

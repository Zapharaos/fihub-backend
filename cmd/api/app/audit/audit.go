// Package audit records the meaningful actions of the API (administration, transactions, imports...) in the audit trail.
//
// The middleware wraps a route group: once the handler answered, the request is classified from its method and
// route pattern, and an event is sent to the security microservice (best effort, never blocking the response).
// Handlers can enrich or cancel their event through Annotate and Skip.
package audit

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/gen/go/auditpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

type contextKey struct{}

// recordTimeout bounds the call recording an event
const recordTimeout = 5 * time.Second

// annotations is the mutable part of the event of a request, shared with the handler through the context
type annotations struct {
	mu       sync.Mutex
	userID   string
	skip     bool
	metadata map[string]any
}

func from(r *http.Request) *annotations {
	a, _ := r.Context().Value(contextKey{}).(*annotations)
	return a
}

// SetUser attributes the event to a user (for the public routes, where no user is authenticated)
func SetUser(r *http.Request, userID string) {
	if a := from(r); a != nil {
		a.mu.Lock()
		a.userID = userID
		a.mu.Unlock()
	}
}

// Annotate adds a metadata entry to the event of the request (no effect outside the audit middleware)
func Annotate(r *http.Request, key string, value any) {
	if a := from(r); a != nil {
		a.mu.Lock()
		if a.metadata == nil {
			a.metadata = map[string]any{}
		}
		a.metadata[key] = value
		a.mu.Unlock()
	}
}

// Skip cancels the event of the request (e.g. an import preview changes nothing)
func Skip(r *http.Request) {
	if a := from(r); a != nil {
		a.mu.Lock()
		a.skip = true
		a.mu.Unlock()
	}
}

// rule classifies the requests whose route pattern starts with prefix
type rule struct {
	prefix       string
	methods      []string // empty means every method but GET/HEAD/OPTIONS
	eventType    string
	resourceType string
}

// rules are evaluated in order, the first match wins. Patterns are relative to the API base path, without trailing slash.
var rules = []rule{
	// OTP requests and validations are not meaningful actions (an empty event type ignores the request)
	{"/auth/register/otp", nil, "", ""},
	{"/user/me/password/otp", nil, "", ""},
	{"/user/me/email/otp", nil, "", ""},
	{"/user/me/email/request", nil, "", ""},

	{"/auth/register", nil, models.AuditUserRegister, "user"},
	{"/auth/password/reset", []string{http.MethodPut}, models.AuditPasswordReset, "user"},
	{"/auth/logout", []string{http.MethodPost}, models.AuditLogout, "session"},

	{"/user/me/password", []string{http.MethodPut}, models.AuditPasswordChange, "user"},
	{"/user/me/email", []string{http.MethodPut}, models.AuditUserUpdate, "user"},
	{"/user/me/avatar", []string{http.MethodDelete}, models.AuditAvatarDelete, "user"},
	{"/user/me/avatar", nil, models.AuditAvatarUpdate, "user"},
	{"/user/me/preferences", nil, models.AuditUserPreferences, "user"},
	{"/user/me/sessions", nil, models.AuditSessionRevoke, "session"},
	{"/user/me/mcp/tokens", []string{http.MethodPost}, models.AuditMCPTokenCreate, "mcp_token"},
	{"/user/me/mcp/tokens", nil, models.AuditMCPTokenRevoke, "mcp_token"},
	{"/user/me", []string{http.MethodDelete}, models.AuditUserDelete, "user"},
	{"/user/me", nil, models.AuditUserUpdate, "user"},
	{"/user/{id}", []string{http.MethodDelete}, models.AuditUserDelete, "user"},

	{"/security/permission", nil, models.AuditPermissionChange, "permission"},
	{"/security/role", nil, models.AuditRoleChange, "role"},

	{"/broker/user", nil, models.AuditUserBrokerChange, "broker"},
	{"/broker/{id}/user", nil, models.AuditUserBrokerChange, "broker"},
	{"/broker", nil, models.AuditBrokerChange, "broker"},

	// Imports (file formats, accounts): the preview changes nothing, only the commit and the cancellation are recorded
	{"/import/preview", nil, "", ""},
	{"/import/{id}/commit", []string{http.MethodPost}, models.AuditTransactionImp, "import"},
	{"/import/{id}", []string{http.MethodDelete}, models.AuditTransactionDel, "import"},
	// Synchronization: the connection test changes nothing, the other writes (settings, credentials, runs) are recorded
	{"/account/{id}/sync/test", nil, "", ""},
	// Bank connections (credentials, connections, renewals, manual synchronizations)
	{"/bank", nil, models.AuditBankChange, "bank_connection"},
	{"/account/{id}/sync", nil, models.AuditAccountSync, "account"},
	{"/account", nil, models.AuditAccountChange, "account"},

	{"/transaction/export", []string{http.MethodGet}, models.AuditTransactionExp, "transaction"},
	{"/transaction/{id}", []string{http.MethodPut}, models.AuditTransactionEdit, "transaction"},
	{"/transaction/{id}", []string{http.MethodDelete}, models.AuditTransactionDel, "transaction"},
	{"/transaction", []string{http.MethodPost}, models.AuditTransactionAdd, "transaction"},

	{"/asset", nil, models.AuditAssetChange, "asset"},
}

func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// normalizePattern makes a chi route pattern relative to the API base path and removes the trailing slashes
func normalizePattern(pattern, basePath string) string {
	pattern = strings.TrimPrefix(pattern, strings.TrimRight(basePath, "/"))
	pattern = strings.ReplaceAll(pattern, "/*", "")
	for strings.Contains(pattern, "//") {
		pattern = strings.ReplaceAll(pattern, "//", "/")
	}
	return strings.TrimRight(pattern, "/")
}

// Classify returns the event type and the resource type of a request (ok is false when it is not audited)
func Classify(method, pattern, basePath string) (eventType, resourceType string, ok bool) {
	pattern = normalizePattern(pattern, basePath)
	for _, r := range rules {
		if pattern != r.prefix && !strings.HasPrefix(pattern, r.prefix+"/") {
			continue
		}
		if len(r.methods) == 0 {
			if isReadMethod(method) {
				continue
			}
		} else if !contains(r.methods, method) {
			continue
		}
		return r.eventType, r.resourceType, r.eventType != ""
	}
	return "", "", false
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// clientIP returns the client IP resolved by the router (trusted proxies only), else the TCP peer address
func clientIP(r *http.Request) string {
	if ip := chimw.GetClientIP(r.Context()); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Middleware records the meaningful requests of the wrapped routes in the audit trail
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := &annotations{}
		r = r.WithContext(context.WithValue(r.Context(), contextKey{}, a))
		ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)

		next.ServeHTTP(ww, r)

		// The route pattern is complete once the handler ran
		routePattern := ""
		if rctx := chi.RouteContext(r.Context()); rctx != nil {
			routePattern = rctx.RoutePattern()
		}
		eventType, resourceType, ok := Classify(r.Method, routePattern, viper.GetString("API_BASE_PATH"))
		if !ok {
			return
		}

		a.mu.Lock()
		skip, userID, metadata := a.skip, a.userID, a.metadata
		a.mu.Unlock()
		if skip {
			return
		}
		if userID == "" {
			userID, _ = r.Context().Value(app.ContextKeyUserID).(string)
		}

		eventStatus := models.AuditStatusSuccess
		if code := ww.Status(); code >= http.StatusBadRequest {
			eventStatus = models.AuditStatusFailure
			if metadata == nil {
				metadata = map[string]any{}
			}
			metadata["http_status"] = code
		}

		record(context.WithoutCancel(r.Context()), &auditpb.RecordEventRequest{
			UserId:       userID,
			EventType:    eventType,
			ResourceType: resourceType,
			ResourceId:   chi.URLParam(r, "id"),
			Status:       eventStatus,
			IpAddress:    clientIP(r),
			UserAgent:    r.UserAgent(),
			MetadataJson: encode(metadata),
		})
	})
}

func encode(metadata map[string]any) string {
	if len(metadata) == 0 {
		return ""
	}
	data, err := json.Marshal(metadata)
	if err != nil {
		return ""
	}
	return string(data)
}

// record sends the event to the security microservice without blocking the response
func record(ctx context.Context, req *auditpb.RecordEventRequest) {
	client := clients.C().Audit()
	if client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, recordTimeout)
		defer cancel()
		if _, err := client.RecordEvent(ctx, req); err != nil {
			zap.L().Warn("Cannot record audit event", zap.String("type", req.GetEventType()), zap.Error(err))
		}
	}()
}

package handlers_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// setUserClients authenticates userID and installs the transaction client mock
func setUserClients(ctrl *gomock.Controller, userID string, resourceID uuid.UUID) *mocks.MockTransactionServiceClient {
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(userID, true).AnyTimes()
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "id").Return(resourceID, true).AnyTimes()
	handlers.ReplaceGlobals(m)
	tc := mocks.NewMockTransactionServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc)))
	return tc
}

func serve(handler http.HandlerFunc, method, target string, body io.Reader, contentType string) *http.Response {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, target, body)
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	handler(w, r)
	return w.Result()
}

func TestAccountHandlersPropagateTheAuthenticatedUser(t *testing.T) {
	ctrl := gomock.NewController(t)
	user, accountID := uuid.NewString(), uuid.New()
	tc := setUserClients(ctrl, user, accountID)

	// the user id always comes from the session, never from the request
	tc.EXPECT().GetAccount(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*transactionpb.GetAccountRequest)
		return req.GetUserId() == user && req.GetId() == accountID.String()
	}}).Return(nil, status.Error(codes.NotFound, "account-not-found"))
	resp := serve(handlers.GetAccount, "GET", "/account/"+accountID.String()+"?user_id="+uuid.NewString(), nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	tc.EXPECT().ListAccounts(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*transactionpb.ListAccountsRequest)
		return req.GetUserId() == user && req.Archived != nil && !req.GetArchived()
	}}).Return(&transactionpb.ListAccountsResponse{}, nil)
	resp = serve(handlers.ListAccounts, "GET", "/account", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	tc.EXPECT().ListAccounts(gomock.Any(), &matcher{func(x any) bool {
		return x.(*transactionpb.ListAccountsRequest).Archived == nil
	}}).Return(&transactionpb.ListAccountsResponse{}, nil)
	resp = serve(handlers.ListAccounts, "GET", "/account?archived=true", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	tc.EXPECT().CreateAccount(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Aborted, "account-name-used"))
	resp = serve(handlers.CreateAccount, "POST", "/account", strings.NewReader(`{"broker_id":"`+uuid.NewString()+`","name":"A","type":"bank"}`), "")
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	tc.EXPECT().DeleteAccount(gomock.Any(), &matcher{func(x any) bool {
		return x.(*transactionpb.DeleteAccountRequest).GetCascade()
	}}).Return(&transactionpb.DeleteAccountResponse{}, nil)
	resp = serve(handlers.DeleteAccount, "DELETE", "/account/x?cascade=true", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	tc.EXPECT().DeleteAccountCredentials(gomock.Any(), gomock.Any()).Return(&transactionpb.DeleteAccountCredentialsResponse{}, nil)
	resp = serve(handlers.DeleteAccountCredentials, "DELETE", "/account/x/credentials", nil, "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestSetAccountCredentialsNeverEchoesTheSecret(t *testing.T) {
	ctrl := gomock.NewController(t)
	tc := setUserClients(ctrl, uuid.NewString(), uuid.New())
	tc.EXPECT().SetAccountCredentials(gomock.Any(), gomock.Any()).Return(&transactionpb.AccountCredentialsResponse{
		HasCredentials: true, Kind: "api_key", Hint: "••••1234"}, nil)

	resp := serve(handlers.SetAccountCredentials, "PUT", "/account/x/credentials",
		strings.NewReader(`{"kind":"api_key","api_key":"KEY-1234","api_secret":"TOP-SECRET"}`), "")
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "••••1234")
	assert.NotContains(t, string(body), "TOP-SECRET")

	resp = serve(handlers.SetAccountCredentials, "PUT", "/account/x/credentials", strings.NewReader(`{"api_secret":`), "")
	body, _ = io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, string(body), "credentials-invalid")
}

func multipartBody(t *testing.T, fields map[string]string, file []byte) (*bytes.Buffer, string) {
	t.Helper()
	buf := &bytes.Buffer{}
	mw := multipart.NewWriter(buf)
	for k, v := range fields {
		require.NoError(t, mw.WriteField(k, v))
	}
	if file != nil {
		fw, err := mw.CreateFormFile("file", "trades.csv")
		require.NoError(t, err)
		_, err = fw.Write(file)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())
	return buf, mw.FormDataContentType()
}

func TestPreviewImport(t *testing.T) {
	user, accountID := uuid.NewString(), uuid.NewString()

	t.Run("forwards the file with the session user", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		tc := setUserClients(ctrl, user, uuid.New())
		tc.EXPECT().PreviewImport(gomock.Any(), &matcher{func(x any) bool {
			req := x.(*transactionpb.PreviewImportRequest)
			return req.GetUserId() == user && req.GetAccountId() == accountID && req.GetPreset() == "auto" &&
				string(req.GetFile()) == "a,b\n" && req.GetFilename() == "trades.csv"
		}}).Return(&transactionpb.PreviewImportResponse{PreviewJson: []byte(`{"id":"x"}`)}, nil)
		body, ct := multipartBody(t, map[string]string{"account_id": accountID, "preset": "auto"}, []byte("a,b\n"))
		resp := serve(handlers.PreviewImport, "POST", "/import/preview", body, ct)
		out, _ := io.ReadAll(resp.Body)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.JSONEq(t, `{"id":"x"}`, string(out))
	})

	t.Run("missing file", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		setUserClients(ctrl, user, uuid.New())
		body, ct := multipartBody(t, map[string]string{"account_id": accountID}, nil)
		resp := serve(handlers.PreviewImport, "POST", "/import/preview", body, ct)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})

	t.Run("too large", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		setUserClients(ctrl, user, uuid.New())
		body, ct := multipartBody(t, map[string]string{"account_id": accountID}, make([]byte, models.ImportMaxFileSize+2<<20))
		resp := serve(handlers.PreviewImport, "POST", "/import/preview", body, ct)
		out, _ := io.ReadAll(resp.Body)
		assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
		assert.Contains(t, string(out), "file-too-large")
	})

	t.Run("another user's account", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		tc := setUserClients(ctrl, user, uuid.New())
		tc.EXPECT().PreviewImport(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "account-not-found"))
		body, ct := multipartBody(t, map[string]string{"account_id": accountID}, []byte("a,b\n"))
		resp := serve(handlers.PreviewImport, "POST", "/import/preview", body, ct)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
}

func TestCommitAndListImports(t *testing.T) {
	ctrl := gomock.NewController(t)
	user, importID := uuid.NewString(), uuid.New()
	tc := setUserClients(ctrl, user, importID)

	tc.EXPECT().CommitImport(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*transactionpb.CommitImportRequest)
		return req.GetUserId() == user && req.GetImportId() == importID.String() && len(req.GetSkipLines()) == 2
	}}).Return(&transactionpb.CommitImportResponse{Imported: 3}, nil)
	resp := serve(handlers.CommitImport, "POST", "/import/x/commit", strings.NewReader(`{"skip_lines":[2,5]}`), "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	tc.EXPECT().CommitImport(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Aborted, "import-already-committed"))
	resp = serve(handlers.CommitImport, "POST", "/import/x/commit", nil, "")
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	resp = serve(handlers.CommitImport, "POST", "/import/x/commit", strings.NewReader(`{"skip_lines":[0]}`), "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	tc.EXPECT().ListImports(gomock.Any(), gomock.Any()).Return(&transactionpb.ListImportsResponse{Total: 0, Page: 1, PageSize: 25}, nil)
	resp = serve(handlers.ListImports, "GET", "/import", nil, "")
	out, _ := io.ReadAll(resp.Body)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{"items":[],"total":0,"page":1,"page_size":25}`, string(out))

	resp = serve(handlers.ListImports, "GET", "/import?page_size=500", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	tc.EXPECT().DeleteImport(gomock.Any(), gomock.Any()).Return(&transactionpb.DeleteImportResponse{Deleted: 3}, nil)
	resp = serve(handlers.DeleteImport, "DELETE", "/import/x", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	resp = serve(handlers.ListImportPresets, "GET", "/import/presets", nil, "")
	out, _ = io.ReadAll(resp.Body)
	assert.Contains(t, string(out), `"id":"binance_trades"`)
	assert.Contains(t, string(out), `"validated":false`)
}

// matcher adapts a predicate to gomock.Matcher
type matcher struct {
	fn func(x any) bool
}

func (m *matcher) Matches(x any) bool { return m.fn(x) }
func (m *matcher) String() string     { return "matches predicate" }

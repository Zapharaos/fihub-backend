package handlers_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func importRequest(t *testing.T, query, filename, content string) *http.Request {
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	if filename != "" {
		part, err := mw.CreateFormFile("file", filename)
		require.NoError(t, err)
		_, _ = part.Write([]byte(content))
	}
	require.NoError(t, mw.Close())
	r := httptest.NewRequest("POST", "/transaction/import?"+query, body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

const importCSV = "date,type,broker,asset_symbol,quantity,price\n" +
	"2024-01-15,BUY,Degiro,AAPL,2,380\n" +
	"2024-01-16,BUY,Nowhere,AAPL,1,190\n"

func setupImport(ctrl *gomock.Controller, create bool) {
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(uuid.NewString(), true).AnyTimes()
	handlers.ReplaceGlobals(m)

	brokerID := uuid.NewString()
	bc := mocks.NewMockBrokerServiceClient(ctrl)
	bc.EXPECT().ListBrokers(gomock.Any(), gomock.Any()).Return(
		&brokerpb.ListBrokersResponse{Brokers: []*brokerpb.Broker{{Id: brokerID, Name: "Degiro"}}}, nil).AnyTimes()
	bc.EXPECT().ListUserBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListUserBrokersResponse{}, nil).AnyTimes()

	tc := mocks.NewMockTransactionServiceClient(ctrl)
	tc.EXPECT().ListAssets(gomock.Any(), gomock.Any()).Return(&transactionpb.ListAssetsResponse{}, nil).AnyTimes()
	tc.EXPECT().FindExistingExternalIds(gomock.Any(), gomock.Any()).Return(&transactionpb.FindExistingExternalIdsResponse{}, nil).AnyTimes()
	if create {
		bc.EXPECT().CreateBrokerUser(gomock.Any(), gomock.Any()).Return(&brokerpb.CreateBrokerUserResponse{}, nil).Times(1)
		tc.EXPECT().CreateAsset(gomock.Any(), gomock.Any()).Return(
			&transactionpb.CreateAssetResponse{Asset: &transactionpb.Asset{Id: uuid.NewString(), Symbol: "AAPL"}}, nil).Times(1)
		tc.EXPECT().CreateTransaction(gomock.Any(), gomock.Any()).Return(
			&transactionpb.CreateTransactionResponse{Transaction: &transactionpb.Transaction{Id: uuid.NewString()}}, nil).Times(1)
	}
	clients.ReplaceGlobals(clients.NewClients(clients.WithBrokerClient(bc), clients.WithTransactionClient(tc)))
}

func TestImportTransactions(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		filename string
		content  string
		status   int
		check    func(t *testing.T, res handlers.ImportResult)
	}{
		{name: "no file", status: http.StatusBadRequest},
		{name: "bad format", filename: "a.pdf", content: "x", status: http.StatusUnsupportedMediaType},
		{name: "empty", filename: "a.csv", content: "", status: http.StatusBadRequest},
		{name: "bad flag", query: "dry_run=maybe", filename: "a.csv", content: importCSV, status: http.StatusBadRequest},
		{name: "missing columns", filename: "a.csv", content: "foo,bar\n1,2\n", status: http.StatusOK,
			check: func(t *testing.T, res handlers.ImportResult) {
				assert.NotEmpty(t, res.Mapping.Missing)
				assert.Empty(t, res.Rows)
			}},
		{name: "dry run", query: "dry_run=true", filename: "a.csv", content: importCSV, status: http.StatusOK,
			check: func(t *testing.T, res handlers.ImportResult) {
				assert.True(t, res.DryRun)
				assert.Equal(t, 2, res.TotalRows)
				assert.Equal(t, 1, res.ValidRows)
				assert.Equal(t, 1, res.ErrorRows)
				assert.Equal(t, 0, res.Created)
				assert.Equal(t, []string{"Degiro"}, res.NewBrokers)
				assert.Equal(t, []string{"AAPL"}, res.NewAssets)
			}},
		{name: "import", filename: "a.csv", content: importCSV, status: http.StatusOK,
			check: func(t *testing.T, res handlers.ImportResult) {
				assert.Equal(t, 1, res.Created)
				assert.Equal(t, 1, res.ErrorRows)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			setupImport(ctrl, tt.name == "import")
			w := httptest.NewRecorder()
			handlers.ImportTransactions(w, importRequest(t, tt.query, tt.filename, tt.content))
			require.Equal(t, tt.status, w.Code, w.Body.String())
			if tt.check != nil {
				var res handlers.ImportResult
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
				tt.check(t, res)
			}
		})
	}
}

func TestGetTransactionImportTemplate(t *testing.T) {
	for _, tt := range []struct {
		query, contentType string
		status             int
	}{
		{"format=csv&lang=fr", "text/csv; charset=utf-8", http.StatusOK},
		{"format=xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", http.StatusOK},
		{"format=pdf", "", http.StatusBadRequest},
	} {
		t.Run(tt.query, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			setupImport(ctrl, false)
			w := httptest.NewRecorder()
			handlers.GetTransactionImportTemplate(w, httptest.NewRequest("GET", "/transaction/import/template?"+tt.query, nil))
			require.Equal(t, tt.status, w.Code)
			if tt.status == http.StatusOK {
				assert.Equal(t, tt.contentType, w.Header().Get("Content-Type"))
				assert.True(t, strings.Contains(w.Header().Get("Content-Disposition"), "attachment"))
				assert.NotEmpty(t, w.Body.Bytes())
			}
		})
	}
}

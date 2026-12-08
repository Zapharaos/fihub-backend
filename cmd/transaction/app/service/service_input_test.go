package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func validProtoInput() *transactionpb.TransactionInput {
	return &transactionpb.TransactionInput{
		AccountId:       uuid.NewString(),
		AssetId:         uuid.NewString(),
		Date:            timestamppb.New(time.Now().AddDate(-1, 0, 0)),
		TransactionType: transactionpb.TransactionType_BUY,
		Quantity:        "0.5",
		Price:           "19.5",
		Currency:        "eur",
		Fee:             "0",
	}
}

func assertCode(t *testing.T, expected codes.Code, err error) {
	t.Helper()
	if expected == codes.OK {
		assert.NoError(t, err)
		return
	}
	s, ok := status.FromError(err)
	assert.True(t, ok)
	assert.Equal(t, expected, s.Code(), err)
}

func TestCreateTransaction(t *testing.T) {
	service := &Service{}
	userID := uuid.New()
	invalid := validProtoInput()
	invalid.Quantity = "-1"

	tests := []struct {
		name      string
		request   *transactionpb.CreateTransactionRequest
		mockSetup func(tr *mocks.TransactionsRepository)
		code      codes.Code
		message   string
	}{
		{"bad user", &transactionpb.CreateTransactionRequest{UserId: "x"}, func(tr *mocks.TransactionsRepository) {}, codes.InvalidArgument, ""},
		{"missing input", &transactionpb.CreateTransactionRequest{UserId: userID.String()}, func(tr *mocks.TransactionsRepository) {}, codes.InvalidArgument, ""},
		{"invalid input", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: invalid}, func(tr *mocks.TransactionsRepository) {}, codes.InvalidArgument, "quantity-invalid"},
		{"duplicate", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: validProtoInput()}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Create(gomock.Any()).Return(uuid.Nil, models.ErrTransactionDup)
		}, codes.Aborted, "transaction-duplicate"},
		{"unknown asset", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: validProtoInput()}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Create(gomock.Any()).Return(uuid.Nil, models.ErrAssetInvalid)
		}, codes.InvalidArgument, "asset-invalid"},
		{"create error", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: validProtoInput()}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Create(gomock.Any()).Return(uuid.Nil, errors.New("error"))
		}, codes.Internal, ""},
		{"get error", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: validProtoInput()}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Create(gomock.Any()).Return(uuid.New(), nil)
			tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{}, false, errors.New("error"))
		}, codes.Internal, ""},
		{"not found", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: validProtoInput()}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Create(gomock.Any()).Return(uuid.New(), nil)
			tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{}, false, nil)
		}, codes.NotFound, ""},
		{"success", &transactionpb.CreateTransactionRequest{UserId: userID.String(), Input: validProtoInput()}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Create(gomock.Any()).DoAndReturn(func(in models.TransactionInput) (uuid.UUID, error) {
				// defaults applied before persisting
				assert.Equal(t, userID, in.UserID)
				assert.Equal(t, "EUR", in.Currency)
				assert.Equal(t, "EUR", in.FeeCurrency)
				assert.Equal(t, models.SourceManual, in.Source)
				assert.Equal(t, "39", in.PriceUnit.Decimal.String())
				return uuid.New(), nil
			})
			tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{ID: uuid.New()}, true, nil)
		}, codes.OK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			tr := mocks.NewTransactionsRepository(ctrl)
			tt.mockSetup(tr)
			restore := repositories.ReplaceGlobals(tr)
			defer restore()

			response, err := service.CreateTransaction(context.Background(), tt.request)
			assertCode(t, tt.code, err)
			if tt.message != "" {
				assert.Equal(t, tt.message, status.Convert(err).Message())
			}
			if tt.code == codes.OK {
				assert.NotNil(t, response.GetTransaction())
			}
		})
	}
}

func TestUpdateTransaction(t *testing.T) {
	service := &Service{}
	userID := uuid.New()
	transactionID := uuid.New()
	request := func() *transactionpb.UpdateTransactionRequest {
		return &transactionpb.UpdateTransactionRequest{TransactionId: transactionID.String(), UserId: userID.String(), Input: validProtoInput()}
	}
	owned := models.Transaction{ID: transactionID, UserID: userID}

	tests := []struct {
		name      string
		request   func() *transactionpb.UpdateTransactionRequest
		mockSetup func(tr *mocks.TransactionsRepository)
		code      codes.Code
	}{
		{"bad transaction id", func() *transactionpb.UpdateTransactionRequest {
			r := request()
			r.TransactionId = "x"
			return r
		}, func(tr *mocks.TransactionsRepository) {}, codes.InvalidArgument},
		{"bad user id", func() *transactionpb.UpdateTransactionRequest {
			r := request()
			r.UserId = "x"
			return r
		}, func(tr *mocks.TransactionsRepository) {}, codes.InvalidArgument},
		{"invalid input", func() *transactionpb.UpdateTransactionRequest {
			r := request()
			r.Input.Currency = "€"
			return r
		}, func(tr *mocks.TransactionsRepository) {}, codes.InvalidArgument},
		{"get error", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(models.Transaction{}, false, errors.New("error"))
		}, codes.Internal},
		{"not found", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(models.Transaction{}, false, nil)
		}, codes.NotFound},
		{"not owner", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(models.Transaction{UserID: uuid.New()}, true, nil)
		}, codes.PermissionDenied},
		{"duplicate", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(owned, true, nil)
			tr.EXPECT().Update(gomock.Any()).Return(models.ErrTransactionDup)
		}, codes.Aborted},
		{"update error", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(owned, true, nil)
			tr.EXPECT().Update(gomock.Any()).Return(errors.New("error"))
		}, codes.Internal},
		{"get after update error", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(owned, true, nil)
			tr.EXPECT().Update(gomock.Any()).Return(nil)
			tr.EXPECT().Get(transactionID).Return(models.Transaction{}, false, errors.New("error"))
		}, codes.Internal},
		{"not found after update", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(owned, true, nil)
			tr.EXPECT().Update(gomock.Any()).Return(nil)
			tr.EXPECT().Get(transactionID).Return(models.Transaction{}, false, nil)
		}, codes.NotFound},
		{"success", request, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().Get(transactionID).Return(owned, true, nil)
			tr.EXPECT().Update(gomock.Any()).DoAndReturn(func(in models.TransactionInput) error {
				assert.Equal(t, transactionID, in.ID)
				return nil
			})
			tr.EXPECT().Get(transactionID).Return(owned, true, nil)
		}, codes.OK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			tr := mocks.NewTransactionsRepository(ctrl)
			tt.mockSetup(tr)
			restore := repositories.ReplaceGlobals(tr)
			defer restore()

			response, err := service.UpdateTransaction(context.Background(), tt.request())
			assertCode(t, tt.code, err)
			if tt.code == codes.OK {
				assert.NotNil(t, response.GetTransaction())
			}
		})
	}
}

func TestListTransactions(t *testing.T) {
	service := &Service{}
	userID := uuid.New().String()
	syncRunID, importID := uuid.New(), uuid.New()
	now := time.Now()

	tests := []struct {
		name      string
		request   *transactionpb.ListTransactionsRequest
		mockSetup func(tr *mocks.TransactionsRepository)
		code      codes.Code
		message   string
	}{
		{"bad user", &transactionpb.ListTransactionsRequest{UserId: "x"}, nil, codes.InvalidArgument, ""},
		{"bad page", &transactionpb.ListTransactionsRequest{UserId: userID, Page: -1}, nil, codes.InvalidArgument, "page-invalid"},
		{"page too big", &transactionpb.ListTransactionsRequest{UserId: userID, PageSize: models.MaxExportRows + 1}, nil, codes.InvalidArgument, "page-invalid"},
		{"bad sort", &transactionpb.ListTransactionsRequest{UserId: userID, Sort: "id"}, nil, codes.InvalidArgument, "sort-invalid"},
		{"bad broker", &transactionpb.ListTransactionsRequest{UserId: userID, BrokerIds: []string{"x"}}, nil, codes.InvalidArgument, ""},
		{"bad asset", &transactionpb.ListTransactionsRequest{UserId: userID, AssetIds: []string{"x"}}, nil, codes.InvalidArgument, "asset-invalid"},
		{"bad type", &transactionpb.ListTransactionsRequest{UserId: userID, Types: []transactionpb.TransactionType{0}}, nil, codes.InvalidArgument, "type-invalid"},
		{"bad currency", &transactionpb.ListTransactionsRequest{UserId: userID, Currency: "€"}, nil, codes.InvalidArgument, "currency-invalid"},
		{"bad range", &transactionpb.ListTransactionsRequest{UserId: userID, From: timestamppb.New(now), To: timestamppb.New(now.Add(-time.Hour))}, nil, codes.InvalidArgument, "date-invalid"},
		{"bad currencies", &transactionpb.ListTransactionsRequest{UserId: userID, Currencies: []string{"EUR", "€"}}, nil, codes.InvalidArgument, "currency-invalid"},
		{"bad source", &transactionpb.ListTransactionsRequest{UserId: userID, Sources: []string{"bank"}}, nil, codes.InvalidArgument, "source-invalid"},
		{"bad amount", &transactionpb.ListTransactionsRequest{UserId: userID, MinAmount: "abc"}, nil, codes.InvalidArgument, "amount-invalid"},
		{"bad amount range", &transactionpb.ListTransactionsRequest{UserId: userID, MinAmount: "10", MaxAmount: "1"}, nil, codes.InvalidArgument, "amount-invalid"},
		{"bad sync run", &transactionpb.ListTransactionsRequest{UserId: userID, SyncRunId: "x"}, nil, codes.InvalidArgument, "sync-run-invalid"},
		{"bad import", &transactionpb.ListTransactionsRequest{UserId: userID, ImportId: "x"}, nil, codes.InvalidArgument, "import-invalid"},
		{"multi-value filters", &transactionpb.ListTransactionsRequest{UserId: userID, Currencies: []string{"eur", "USD"},
			Sources: []string{"CSV", "api"}, MinAmount: "1.5", MaxAmount: "100", SyncRunId: syncRunID.String(), ImportId: importID.String()},
			func(tr *mocks.TransactionsRepository) {
				tr.EXPECT().List(gomock.Any()).DoAndReturn(func(f models.TransactionFilter) ([]models.Transaction, int64, error) {
					assert.Equal(t, []string{"EUR", "USD"}, f.Currencies)
					assert.Equal(t, []models.TransactionSource{models.SourceCSV, models.SourceAPI}, f.Sources)
					assert.Equal(t, "1.5", f.MinAmount.String())
					assert.Equal(t, "100", f.MaxAmount.String())
					assert.Equal(t, syncRunID, f.SyncRunID)
					assert.Equal(t, importID, f.ImportID)
					return nil, 0, nil
				})
			}, codes.OK, ""},
		{"list error", &transactionpb.ListTransactionsRequest{UserId: userID}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().List(gomock.Any()).Return(nil, int64(0), errors.New("error"))
		}, codes.Internal, ""},
		{"sort error", &transactionpb.ListTransactionsRequest{UserId: userID}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().List(gomock.Any()).Return(nil, int64(0), models.ErrSortInvalid)
		}, codes.InvalidArgument, "sort-invalid"},
		{"success", &transactionpb.ListTransactionsRequest{
			UserId: userID, Page: 2, PageSize: 10,
			BrokerIds: []string{uuid.NewString()}, AssetIds: []string{uuid.NewString()},
			Types:    []transactionpb.TransactionType{transactionpb.TransactionType_BUY, transactionpb.TransactionType_DIVIDEND},
			Currency: "usd", From: timestamppb.New(now.Add(-time.Hour)), To: timestamppb.New(now), Search: "btc", Sort: "asset",
		}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().List(gomock.Any()).DoAndReturn(func(f models.TransactionFilter) ([]models.Transaction, int64, error) {
				assert.Equal(t, 2, f.Page)
				assert.Equal(t, 10, f.PageSize)
				assert.Equal(t, "USD", f.Currency)
				assert.Equal(t, []models.TransactionType{models.BUY, models.DIVIDEND}, f.Types)
				assert.Equal(t, "asset", f.Sort)
				assert.NotNil(t, f.From)
				assert.NotNil(t, f.To)
				return []models.Transaction{{ID: uuid.New()}}, 11, nil
			})
		}, codes.OK, ""},
		{"defaults", &transactionpb.ListTransactionsRequest{UserId: userID}, func(tr *mocks.TransactionsRepository) {
			tr.EXPECT().List(gomock.Any()).DoAndReturn(func(f models.TransactionFilter) ([]models.Transaction, int64, error) {
				assert.Equal(t, 1, f.Page)
				assert.Equal(t, models.DefaultTransactionPageSize, f.PageSize)
				assert.Equal(t, models.DefaultTransactionSort, f.Sort)
				return nil, 0, nil
			})
		}, codes.OK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			tr := mocks.NewTransactionsRepository(ctrl)
			if tt.mockSetup != nil {
				tt.mockSetup(tr)
			}
			restore := repositories.ReplaceGlobals(tr)
			defer restore()

			response, err := service.ListTransactions(context.Background(), tt.request)
			assertCode(t, tt.code, err)
			if tt.message != "" {
				assert.Equal(t, tt.message, status.Convert(err).Message())
			}
			if tt.name == "success" {
				assert.Equal(t, int64(11), response.GetTotal())
				assert.Equal(t, int32(2), response.GetPage())
				assert.Len(t, response.GetTransactions(), 1)
			}
		})
	}
}

// setPermission replaces the security facade with one granting (or not) every permission
func setPermission(ctrl *gomock.Controller, granted bool) {
	checker := mocks.NewMockPublicSecurityServiceClient(ctrl)
	checker.EXPECT().CheckPermission(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&securitypb.CheckPermissionResponse{HasPermission: granted}, nil).AnyTimes()
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(checker))
}

func validAssetInput() *transactionpb.AssetInput {
	return &transactionpb.AssetInput{Symbol: "BTC", Name: "Bitcoin", Type: "crypto"}
}

func TestAssets(t *testing.T) {
	service := &Service{}
	assetID := uuid.New()
	asset := models.Asset{ID: assetID, Symbol: "BTC", Name: "Bitcoin", Type: models.AssetCrypto}
	ctx := context.Background()

	run := func(name string, granted bool, setup func(ar *mocks.AssetsRepository), call func() error, code codes.Code) {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ar := mocks.NewAssetsRepository(ctrl)
			setup(ar)
			restore := repositories.ReplaceAssetGlobals(ar)
			defer restore()
			setPermission(ctrl, granted)
			assertCode(t, code, call())
		})
	}
	none := func(ar *mocks.AssetsRepository) {}

	// Create
	create := func() error {
		_, err := service.CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: validAssetInput()})
		return err
	}
	run("create invalid", true, none, func() error {
		_, err := service.CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: &transactionpb.AssetInput{Symbol: "X"}})
		return err
	}, codes.InvalidArgument)
	run("create error", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Create(gomock.Any()).Return(uuid.Nil, errors.New("error"))
	}, create, codes.Internal)
	run("create get error", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Create(gomock.Any()).Return(assetID, nil)
		ar.EXPECT().Get(assetID).Return(models.Asset{}, false, errors.New("error"))
	}, create, codes.Internal)
	run("create success", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Create(gomock.Any()).Return(assetID, nil)
		ar.EXPECT().Get(assetID).Return(asset, true, nil)
	}, create, codes.OK)
	run("create duplicate without existing", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Create(gomock.Any()).Return(uuid.Nil, models.ErrAssetExists)
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(models.Asset{}, false, nil)
	}, create, codes.Aborted)
	t.Run("create duplicate returns existing asset", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		ar := mocks.NewAssetsRepository(ctrl)
		ar.EXPECT().Create(gomock.Any()).Return(uuid.Nil, models.ErrAssetExists)
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(asset, true, nil)
		restore := repositories.ReplaceAssetGlobals(ar)
		defer restore()

		err := create()
		st := status.Convert(err)
		assert.Equal(t, codes.Aborted, st.Code())
		assert.Equal(t, "asset-exists", st.Message())
		assert.Len(t, st.Details(), 1)
		assert.Equal(t, assetID.String(), st.Details()[0].(*transactionpb.Asset).GetId())
	})

	// Get
	get := func() error {
		_, err := service.GetAsset(ctx, &transactionpb.GetAssetRequest{Id: assetID.String()})
		return err
	}
	run("get bad id", true, none, func() error {
		_, err := service.GetAsset(ctx, &transactionpb.GetAssetRequest{Id: "x"})
		return err
	}, codes.InvalidArgument)
	run("get not found", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(models.Asset{}, false, nil)
	}, get, codes.NotFound)
	run("get success", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(asset, true, nil)
	}, get, codes.OK)

	// Update
	update := func() error {
		_, err := service.UpdateAsset(ctx, &transactionpb.UpdateAssetRequest{Id: assetID.String(), Input: validAssetInput()})
		return err
	}
	run("update forbidden", false, none, update, codes.PermissionDenied)
	run("update bad id", true, none, func() error {
		_, err := service.UpdateAsset(ctx, &transactionpb.UpdateAssetRequest{Id: "x", Input: validAssetInput()})
		return err
	}, codes.InvalidArgument)
	run("update invalid", true, none, func() error {
		_, err := service.UpdateAsset(ctx, &transactionpb.UpdateAssetRequest{Id: assetID.String(), Input: &transactionpb.AssetInput{}})
		return err
	}, codes.InvalidArgument)
	run("update not found", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(models.Asset{}, false, nil)
	}, update, codes.NotFound)
	run("update conflict", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(asset, true, nil)
		ar.EXPECT().Update(assetID, gomock.Any()).Return(models.ErrAssetExists)
	}, update, codes.Aborted)
	run("update success", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(asset, true, nil).Times(2)
		ar.EXPECT().Update(assetID, gomock.Any()).Return(nil)
	}, update, codes.OK)

	// Delete
	del := func() error {
		_, err := service.DeleteAsset(ctx, &transactionpb.DeleteAssetRequest{Id: assetID.String()})
		return err
	}
	run("delete forbidden", false, none, del, codes.PermissionDenied)
	run("delete bad id", true, none, func() error {
		_, err := service.DeleteAsset(ctx, &transactionpb.DeleteAssetRequest{Id: "x"})
		return err
	}, codes.InvalidArgument)
	run("delete not found", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(models.Asset{}, false, nil)
	}, del, codes.NotFound)
	run("delete in use", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(asset, true, nil)
		ar.EXPECT().Delete(assetID).Return(models.ErrAssetInUse)
	}, del, codes.Aborted)
	run("delete success", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().Get(assetID).Return(asset, true, nil)
		ar.EXPECT().Delete(assetID).Return(nil)
	}, del, codes.OK)

	// List
	run("list bad page", true, none, func() error {
		_, err := service.ListAssets(ctx, &transactionpb.ListAssetsRequest{PageSize: 1000})
		return err
	}, codes.InvalidArgument)
	run("list bad type", true, none, func() error {
		_, err := service.ListAssets(ctx, &transactionpb.ListAssetsRequest{Type: "coin"})
		return err
	}, codes.InvalidArgument)
	run("list error", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().List(gomock.Any()).Return(nil, int64(0), errors.New("error"))
	}, func() error {
		_, err := service.ListAssets(ctx, &transactionpb.ListAssetsRequest{})
		return err
	}, codes.Internal)
	run("list success", true, func(ar *mocks.AssetsRepository) {
		ar.EXPECT().List(models.AssetFilter{Search: "bt", Type: models.AssetCrypto, Page: 1, PageSize: models.DefaultAssetPageSize}).
			Return([]models.Asset{asset}, int64(1), nil)
	}, func() error {
		_, err := service.ListAssets(ctx, &transactionpb.ListAssetsRequest{Search: "bt", Type: "crypto"})
		return err
	}, codes.OK)
}

// TestCreateAsset_PriceMapping tests that a candidate chosen by a user maps an existing asset without price mapping
func TestCreateAsset_PriceMapping(t *testing.T) {
	service := &Service{}
	ctx := context.Background()
	unmapped := models.Asset{ID: uuid.New(), Symbol: "CW8", Name: "Amundi", Type: models.AssetETF, PriceSource: models.PriceSourceNone}
	sourceID, eur := "CW8.PA", "EUR"
	mapped := unmapped
	mapped.PriceSource, mapped.PriceSourceID, mapped.QuoteCurrency = models.PriceSourceYahoo, &sourceID, &eur
	input := &transactionpb.AssetInput{Symbol: "CW8", Name: "Amundi", Type: "etf", PriceSource: "yahoo",
		PriceSourceId: &sourceID, QuoteCurrency: &eur}

	run := func(name string, setup func(ar *mocks.AssetsRepository), code codes.Code) {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ar := mocks.NewAssetsRepository(ctrl)
			ar.EXPECT().Create(gomock.Any()).Return(uuid.Nil, models.ErrAssetExists)
			setup(ar)
			restore := repositories.ReplaceAssetGlobals(ar)
			defer restore()
			resp, err := service.CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: input})
			assertCode(t, code, err)
			if code == codes.OK {
				assert.Equal(t, "yahoo", resp.GetAsset().GetPriceSource())
			}
		})
	}

	t.Run("logo other than coingecko refused on creation", func(t *testing.T) {
		logo := "https://example.com/logo.png"
		in := validAssetInput()
		in.LogoUrl = &logo
		_, err := service.CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: in})
		assertCode(t, codes.InvalidArgument, err)
		assert.Equal(t, models.ErrAssetLogoInvalid.Error(), status.Convert(err).Message())
	})

	run("existing asset mapped", func(ar *mocks.AssetsRepository) {
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(unmapped, true, nil)
		ar.EXPECT().SetPriceMapping(unmapped.ID, gomock.Any()).Return(true, nil)
		ar.EXPECT().Get(unmapped.ID).Return(mapped, true, nil)
	}, codes.OK)
	run("existing asset already mapped", func(ar *mocks.AssetsRepository) {
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(mapped, true, nil).Times(2)
	}, codes.Aborted)
	run("mapping error", func(ar *mocks.AssetsRepository) {
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(unmapped, true, nil).Times(2)
		ar.EXPECT().SetPriceMapping(unmapped.ID, gomock.Any()).Return(false, errors.New("error"))
	}, codes.Aborted)
	run("mapped meanwhile", func(ar *mocks.AssetsRepository) {
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(unmapped, true, nil).Times(2)
		ar.EXPECT().SetPriceMapping(unmapped.ID, gomock.Any()).Return(false, nil)
	}, codes.Aborted)
	run("reload error", func(ar *mocks.AssetsRepository) {
		ar.EXPECT().FindDuplicate(gomock.Any()).Return(unmapped, true, nil).Times(2)
		ar.EXPECT().SetPriceMapping(unmapped.ID, gomock.Any()).Return(true, nil)
		ar.EXPECT().Get(unmapped.ID).Return(models.Asset{}, false, errors.New("error"))
	}, codes.Aborted)

	t.Run("invalid mapping", func(t *testing.T) {
		_, err := service.CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: &transactionpb.AssetInput{
			Symbol: "CW8", Name: "Amundi", Type: "etf", PriceSource: "yahoo"}})
		assertCode(t, codes.InvalidArgument, err)
		assert.Equal(t, "asset-price-mapping-invalid", status.Convert(err).Message())
	})
}

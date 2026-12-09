package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/service"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// fakePrices is a pricing.Service with fixed results
type fakePrices struct {
	closes     map[string]decimal.Decimal
	candidates []pricing.Candidate
	err        error
	start, end time.Time
}

func (f *fakePrices) Closes(_ context.Context, _ pricing.Asset, start, end time.Time) (map[string]decimal.Decimal, error) {
	f.start, f.end = start, end
	return f.closes, f.err
}

func (f *fakePrices) Search(context.Context, string) ([]pricing.Candidate, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.candidates, nil
}

// fakeStore is a pricing.Repository recording the manual prices
type fakeStore struct {
	upserted []pricing.Price
	deleted  bool
	err      error
}

func (f *fakeStore) GetRange(context.Context, uuid.UUID, time.Time, time.Time) (map[string]decimal.Decimal, error) {
	return nil, nil
}
func (f *fakeStore) LastBefore(context.Context, uuid.UUID, time.Time) (decimal.Decimal, bool, error) {
	return decimal.Zero, false, nil
}
func (f *fakeStore) Insert(context.Context, []pricing.Price) error { return nil }
func (f *fakeStore) Upsert(_ context.Context, p pricing.Price) error {
	f.upserted = append(f.upserted, p)
	return f.err
}
func (f *fakeStore) Delete(context.Context, uuid.UUID, time.Time) (bool, error) {
	return f.deleted, f.err
}

func day(s string) time.Time {
	d, _ := time.Parse(pricing.DateLayout, s)
	return d
}

type fixture struct {
	svc    *service.Service
	memory *repositories.Memory
	prices *fakePrices
	store  *fakeStore
	yahoo  models.Asset
	manual models.Asset
	user   uuid.UUID
}

func setup(t *testing.T) fixture {
	memory := repositories.NewMemory()
	t.Cleanup(repositories.ReplaceGlobals(memory))
	prices := &fakePrices{}
	t.Cleanup(pricing.ReplaceGlobals(prices))
	store := &fakeStore{deleted: true}
	t.Cleanup(pricing.ReplaceRepositoryGlobals(store))

	sourceID, eur := "CW8.PA", "EUR"
	yahoo := models.Asset{ID: uuid.New(), Symbol: "CW8", Name: "Amundi MSCI World", Type: models.AssetETF,
		PriceSource: models.PriceSourceYahoo, PriceSourceID: &sourceID, QuoteCurrency: &eur}
	manual := models.Asset{ID: uuid.New(), Symbol: "FE", Name: "Fonds euros", Type: models.AssetFund,
		PriceSource: models.PriceSourceManual, QuoteCurrency: &eur}
	memory.Assets[yahoo.ID], memory.Assets[manual.ID] = yahoo, manual
	user := uuid.New()
	memory.Holders[user] = map[uuid.UUID]bool{manual.ID: true}

	svc := &service.Service{Engine: worker.New(worker.Config{}), Now: func() time.Time { return day("2025-01-10") }}
	return fixture{svc: svc, memory: memory, prices: prices, store: store, yahoo: yahoo, manual: manual, user: user}
}

func code(err error) codes.Code {
	return status.Code(err)
}

func TestSearchAssets(t *testing.T) {
	f := setup(t)
	f.prices.candidates = []pricing.Candidate{
		{Symbol: "CW8", Source: models.PriceSourceYahoo, SourceID: "CW8.PA"},
		{Symbol: "CW8", Source: models.PriceSourceYahoo, SourceID: "CW8.MI"},
	}

	resp, err := f.svc.SearchAssets(context.Background(), &pricingpb.SearchAssetsRequest{Query: " cw8 "})
	require.NoError(t, err)
	require.Len(t, resp.GetAssets(), 1)
	assert.Equal(t, f.yahoo.ID.String(), resp.GetAssets()[0].GetId())
	require.Len(t, resp.GetCandidates(), 1, "the candidate known locally is omitted")
	assert.Equal(t, "CW8.MI", resp.GetCandidates()[0].GetSourceId())

	// A provider failure only removes the candidates
	f.prices.err = errors.New("down")
	resp, err = f.svc.SearchAssets(context.Background(), &pricingpb.SearchAssetsRequest{Query: "cw8"})
	require.NoError(t, err)
	assert.Len(t, resp.GetAssets(), 1)
	assert.Empty(t, resp.GetCandidates())

	_, err = f.svc.SearchAssets(context.Background(), &pricingpb.SearchAssetsRequest{Query: " "})
	assert.Equal(t, codes.InvalidArgument, code(err))

	f.memory.Err = errors.New("db down")
	_, err = f.svc.SearchAssets(context.Background(), &pricingpb.SearchAssetsRequest{Query: "cw8"})
	assert.Equal(t, codes.Internal, code(err))
}

func TestGetAssetPrices(t *testing.T) {
	f := setup(t)
	f.prices.closes = map[string]decimal.Decimal{
		"2025-01-03": decimal.RequireFromString("101"),
		"2025-01-02": decimal.RequireFromString("100"),
	}

	resp, err := f.svc.GetAssetPrices(context.Background(), &pricingpb.GetAssetPricesRequest{
		AssetId: f.yahoo.ID.String(), Start: "2025-01-02", End: "2025-01-03"})
	require.NoError(t, err)
	require.Len(t, resp.GetPrices(), 2)
	assert.Equal(t, "2025-01-02", resp.GetPrices()[0].GetDate(), "sorted by day")
	assert.Equal(t, "101", resp.GetPrices()[1].GetClose())
	assert.Equal(t, "EUR", resp.GetPrices()[1].GetCurrency())
	assert.Equal(t, "yahoo", resp.GetPrices()[1].GetSource())

	// Default range: the last year
	_, err = f.svc.GetAssetPrices(context.Background(), &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String()})
	require.NoError(t, err)
	assert.Equal(t, day("2025-01-10"), f.prices.end)
	assert.Equal(t, day("2024-01-11"), f.prices.start)

	tests := []struct {
		name string
		req  *pricingpb.GetAssetPricesRequest
		code codes.Code
	}{
		{"invalid id", &pricingpb.GetAssetPricesRequest{AssetId: "x"}, codes.InvalidArgument},
		{"unknown asset", &pricingpb.GetAssetPricesRequest{AssetId: uuid.NewString()}, codes.NotFound},
		{"invalid start", &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String(), Start: "x"}, codes.InvalidArgument},
		{"invalid end", &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String(), End: "x"}, codes.InvalidArgument},
		{"start after end", &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String(), Start: "2025-01-05", End: "2025-01-01"}, codes.InvalidArgument},
		{"too long", &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String(), Start: "1950-01-01", End: "2025-01-01"}, codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.svc.GetAssetPrices(context.Background(), tt.req)
			assert.Equal(t, tt.code, code(err))
		})
	}

	f.prices.err = errors.New("db down")
	_, err = f.svc.GetAssetPrices(context.Background(), &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String()})
	assert.Equal(t, codes.Internal, code(err))

	f.memory.Err = errors.New("db down")
	_, err = f.svc.GetAssetPrices(context.Background(), &pricingpb.GetAssetPricesRequest{AssetId: f.yahoo.ID.String()})
	assert.Equal(t, codes.Internal, code(err))
}

func TestRefreshPrices(t *testing.T) {
	f := setup(t)

	resp, err := f.svc.RefreshPrices(context.Background(), &pricingpb.RefreshPricesRequest{AssetId: f.yahoo.ID.String()})
	require.NoError(t, err)
	assert.True(t, resp.GetQueued())

	_, err = f.svc.RefreshPrices(context.Background(), &pricingpb.RefreshPricesRequest{AssetId: f.manual.ID.String()})
	assert.Equal(t, codes.FailedPrecondition, code(err), "a manual asset has no provider")

	_, err = f.svc.RefreshPrices(context.Background(), &pricingpb.RefreshPricesRequest{AssetId: uuid.NewString()})
	assert.Equal(t, codes.NotFound, code(err))

	// Every held asset, until the queue is full
	for {
		if _, err = f.svc.RefreshPrices(context.Background(), &pricingpb.RefreshPricesRequest{}); err != nil {
			break
		}
	}
	assert.Equal(t, codes.Aborted, code(err))
}

func TestUpsertManualPrice(t *testing.T) {
	f := setup(t)
	req := func(asset uuid.UUID, date, close string) *pricingpb.UpsertManualPriceRequest {
		return &pricingpb.UpsertManualPriceRequest{UserId: f.user.String(), AssetId: asset.String(), Date: date, Close: close}
	}

	resp, err := f.svc.UpsertManualPrice(context.Background(), req(f.manual.ID, "2025-01-05", "104.2"))
	require.NoError(t, err)
	assert.Equal(t, "104.2", resp.GetPrice().GetClose())
	assert.Equal(t, "manual", resp.GetPrice().GetSource())
	require.Len(t, f.store.upserted, 1)
	assert.Equal(t, day("2025-01-05"), f.store.upserted[0].Date)

	tests := []struct {
		name string
		req  *pricingpb.UpsertManualPriceRequest
		code codes.Code
		msg  string
	}{
		{"invalid close", req(f.manual.ID, "2025-01-05", "x"), codes.InvalidArgument, "price-close-invalid"},
		{"negative close", req(f.manual.ID, "2025-01-05", "-1"), codes.InvalidArgument, "price-close-invalid"},
		{"future day", req(f.manual.ID, "2025-02-01", "1"), codes.InvalidArgument, "price-date-invalid"},
		{"invalid day", req(f.manual.ID, "01/02/2025", "1"), codes.InvalidArgument, "price-date-invalid"},
		{"not manual", req(f.yahoo.ID, "2025-01-05", "1"), codes.FailedPrecondition, "asset-price-not-manual"},
		{"unknown asset", req(uuid.New(), "2025-01-05", "1"), codes.NotFound, "asset-not-found"},
		{"invalid user", &pricingpb.UpsertManualPriceRequest{UserId: "x", AssetId: f.manual.ID.String(), Date: "2025-01-05", Close: "1"}, codes.InvalidArgument, "user-id-invalid"},
		{"not held", &pricingpb.UpsertManualPriceRequest{UserId: uuid.NewString(), AssetId: f.manual.ID.String(), Date: "2025-01-05", Close: "1"}, codes.FailedPrecondition, "asset-not-held"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.svc.UpsertManualPrice(context.Background(), tt.req)
			assert.Equal(t, tt.code, code(err))
			assert.Equal(t, tt.msg, status.Convert(err).Message())
		})
	}

	f.store.err = errors.New("db down")
	_, err = f.svc.UpsertManualPrice(context.Background(), req(f.manual.ID, "2025-01-05", "1"))
	assert.Equal(t, codes.Internal, code(err))
}

func TestDeleteManualPrice(t *testing.T) {
	f := setup(t)
	req := &pricingpb.DeleteManualPriceRequest{UserId: f.user.String(), AssetId: f.manual.ID.String(), Date: "2025-01-05"}

	_, err := f.svc.DeleteManualPrice(context.Background(), req)
	assert.NoError(t, err)

	f.store.deleted = false
	_, err = f.svc.DeleteManualPrice(context.Background(), req)
	assert.Equal(t, codes.NotFound, code(err))

	f.store.err = errors.New("db down")
	_, err = f.svc.DeleteManualPrice(context.Background(), req)
	assert.Equal(t, codes.Internal, code(err))

	_, err = f.svc.DeleteManualPrice(context.Background(), &pricingpb.DeleteManualPriceRequest{UserId: f.user.String(), AssetId: f.manual.ID.String(), Date: "x"})
	assert.Equal(t, codes.InvalidArgument, code(err))

	_, err = f.svc.DeleteManualPrice(context.Background(), &pricingpb.DeleteManualPriceRequest{UserId: f.user.String(), AssetId: f.yahoo.ID.String(), Date: "2025-01-05"})
	assert.Equal(t, codes.FailedPrecondition, code(err))

	f.memory.Err = errors.New("db down")
	_, err = f.svc.DeleteManualPrice(context.Background(), req)
	assert.Equal(t, codes.Internal, code(err))
}

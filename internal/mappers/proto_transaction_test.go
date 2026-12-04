package mappers

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func Test_TransactionTypeProtoRoundTrip(t *testing.T) {
	for _, tt := range models.TransactionTypes {
		p := TransactionTypeToProto(tt)
		assert.NotEqual(t, transactionpb.TransactionType_TRANSACTION_TYPE_UNSPECIFIED, p, tt)
		assert.Equal(t, tt, TransactionTypeFromProto(p))
	}
	assert.Equal(t, transactionpb.TransactionType_TRANSACTION_TYPE_UNSPECIFIED, TransactionTypeToProto("NOPE"))
	assert.Equal(t, transactionpb.TransactionType_TRANSACTION_TYPE_UNSPECIFIED, TransactionTypeToProto("TRANSACTION_TYPE_UNSPECIFIED"))
	assert.Equal(t, models.TransactionType(""), TransactionTypeFromProto(transactionpb.TransactionType_TRANSACTION_TYPE_UNSPECIFIED))
	assert.Equal(t, models.TransactionType(""), TransactionTypeFromProto(transactionpb.TransactionType(99)))

	types := []models.TransactionType{models.BUY, models.SPLIT}
	assert.Equal(t, types, TransactionTypesFromProto(TransactionTypesToProto(types)))
}

func Test_TransactionInputProtoRoundTrip(t *testing.T) {
	notes := "hello"
	extID := "ext-1"
	input := models.TransactionInput{
		BrokerID:    uuid.New(),
		AssetID:     uuid.New(),
		Date:        time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
		Type:        models.StakingReward,
		Quantity:    decimal.RequireFromString("0.00012345"),
		Price:       decimal.RequireFromString("19.5"),
		PriceUnit:   decimal.NewNullDecimal(decimal.RequireFromString("3.3")),
		Currency:    "USDT",
		Fee:         decimal.RequireFromString("0.1"),
		FeeCurrency: "BTC",
		Source:      models.SourceCSV,
		ExternalID:  &extID,
		Notes:       &notes,
	}
	result, err := TransactionInputFromProto(TransactionInputToProto(input))
	assert.NoError(t, err)
	assert.Equal(t, input.BrokerID, result.BrokerID)
	assert.Equal(t, input.AssetID, result.AssetID)
	assert.Equal(t, input.Date, result.Date)
	assert.Equal(t, input.Type, result.Type)
	assert.True(t, input.Quantity.Equal(result.Quantity))
	assert.True(t, input.Price.Equal(result.Price))
	assert.True(t, input.PriceUnit.Decimal.Equal(result.PriceUnit.Decimal))
	assert.True(t, input.Fee.Equal(result.Fee))
	assert.Equal(t, input.Currency, result.Currency)
	assert.Equal(t, input.FeeCurrency, result.FeeCurrency)
	assert.Equal(t, input.Source, result.Source)
	assert.Equal(t, extID, *result.ExternalID)
	assert.Equal(t, notes, *result.Notes)

	// Missing price unit stays missing
	input.PriceUnit = decimal.NullDecimal{}
	result, err = TransactionInputFromProto(TransactionInputToProto(input))
	assert.NoError(t, err)
	assert.False(t, result.PriceUnit.Valid)
}

func Test_TransactionInputFromProtoErrors(t *testing.T) {
	valid := func() *transactionpb.TransactionInput {
		return &transactionpb.TransactionInput{AccountId: uuid.NewString(), AssetId: uuid.NewString()}
	}
	tests := []struct {
		name   string
		mutate func(in *transactionpb.TransactionInput)
		err    string
	}{
		{"account", func(in *transactionpb.TransactionInput) { in.AccountId = "x" }, "account-required"},
		{"asset", func(in *transactionpb.TransactionInput) { in.AssetId = "x" }, "asset-invalid"},
		{"quantity", func(in *transactionpb.TransactionInput) { in.Quantity = "abc" }, "quantity-invalid"},
		{"price", func(in *transactionpb.TransactionInput) { in.Price = "abc" }, "price-invalid"},
		{"price unit", func(in *transactionpb.TransactionInput) { in.PriceUnit = "abc" }, "price-invalid"},
		{"fee", func(in *transactionpb.TransactionInput) { in.Fee = "abc" }, "fee-invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := valid()
			tt.mutate(in)
			_, err := TransactionInputFromProto(in)
			assert.EqualError(t, err, tt.err)
		})
	}
	_, err := TransactionInputFromProto(nil)
	assert.Error(t, err)
}

func Test_TransactionProtoRoundTrip(t *testing.T) {
	isin := "US0378331005"
	notes := "n"
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	asset := models.Asset{ID: uuid.New(), Symbol: "AAPL", Name: "Apple", Type: models.AssetStock, ISIN: &isin, CreatedAt: now, UpdatedAt: now}
	transaction := models.Transaction{
		ID:          uuid.New(),
		UserID:      uuid.New(),
		BrokerID:    uuid.New(),
		AssetID:     asset.ID,
		Asset:       asset,
		Date:        now,
		Type:        models.SELL,
		Quantity:    decimal.RequireFromString("2"),
		Price:       decimal.RequireFromString("300.10"),
		PriceUnit:   decimal.RequireFromString("150.05"),
		Currency:    "USD",
		Fee:         decimal.RequireFromString("1"),
		FeeCurrency: "USD",
		Source:      models.SourceManual,
		Notes:       &notes,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	result := TransactionFromProto(TransactionToProto(transaction))
	assert.Equal(t, transaction.ID, result.ID)
	assert.Equal(t, transaction.BrokerID, result.BrokerID)
	assert.Equal(t, transaction.BrokerID, result.Broker.ID)
	assert.Equal(t, asset, result.Asset)
	assert.Equal(t, "300.1", result.Price.String())
	assert.Equal(t, "150.05", result.PriceUnit.String())
	assert.Equal(t, transaction.Date, result.Date)
	assert.Equal(t, transaction.Currency, result.Currency)
	assert.Equal(t, notes, *result.Notes)

	// broker / asset ids fall back to the embedded objects
	transaction.BrokerID = uuid.Nil
	transaction.Broker = models.Broker{ID: uuid.New()}
	transaction.AssetID = uuid.Nil
	p := TransactionToProto(transaction)
	assert.Equal(t, transaction.Broker.ID.String(), p.BrokerId)
	assert.Equal(t, asset.ID.String(), p.AssetId)

	assert.Len(t, TransactionsFromProto(TransactionsToProto([]models.Transaction{transaction, transaction})), 2)

	// Garbage in, zero values out
	bad := TransactionFromProto(&transactionpb.Transaction{Id: "x", Quantity: "x", Date: timestamppb.New(now)})
	assert.Equal(t, uuid.Nil, bad.ID)
	assert.True(t, bad.Quantity.IsZero())
	assert.True(t, TransactionFromProto(&transactionpb.Transaction{}).Date.IsZero())
}

func Test_AssetProto(t *testing.T) {
	isin := "FR0010315770"
	input := models.AssetInput{Symbol: "CW8", Name: "Amundi MSCI World", Type: models.AssetETF, ISIN: &isin}
	assert.Equal(t, input, AssetInputFromProto(AssetInputToProto(input)))

	assets := []models.Asset{{ID: uuid.New(), Symbol: "BTC", Name: "Bitcoin", Type: models.AssetCrypto, CreatedAt: time.Unix(0, 0).UTC(), UpdatedAt: time.Unix(0, 0).UTC()}}
	assert.Equal(t, assets, AssetsFromProto(AssetsToProto(assets)))
}

func Test_DecimalFromProto(t *testing.T) {
	d, err := DecimalFromProto("")
	assert.NoError(t, err)
	assert.True(t, d.IsZero())
	_, err = DecimalFromProto("1,5")
	assert.Error(t, err)
}

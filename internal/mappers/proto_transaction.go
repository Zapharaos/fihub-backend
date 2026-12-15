package mappers

import (
	"errors"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	errInputMissing  = errors.New("input-missing")
	errQuantityParse = errors.New("quantity-invalid")
	errPriceParse    = errors.New("price-invalid")
	errFeeParse      = errors.New("fee-invalid")
)

// TransactionTypeToProto converts a models.TransactionType to a transactionpb.TransactionType
func TransactionTypeToProto(t models.TransactionType) transactionpb.TransactionType {
	if v, ok := transactionpb.TransactionType_value[string(t)]; ok && v != 0 {
		return transactionpb.TransactionType(v)
	}
	return transactionpb.TransactionType_TRANSACTION_TYPE_UNSPECIFIED
}

// TransactionTypeFromProto converts a transactionpb.TransactionType to a models.TransactionType
func TransactionTypeFromProto(t transactionpb.TransactionType) models.TransactionType {
	if t == transactionpb.TransactionType_TRANSACTION_TYPE_UNSPECIFIED {
		return ""
	}
	if name, ok := transactionpb.TransactionType_name[int32(t)]; ok {
		return models.TransactionType(name)
	}
	return ""
}

// TransactionTypesToProto converts a slice of models.TransactionType
func TransactionTypesToProto(types []models.TransactionType) []transactionpb.TransactionType {
	result := make([]transactionpb.TransactionType, len(types))
	for i, t := range types {
		result[i] = TransactionTypeToProto(t)
	}
	return result
}

// TransactionTypesFromProto converts a slice of transactionpb.TransactionType
func TransactionTypesFromProto(types []transactionpb.TransactionType) []models.TransactionType {
	result := make([]models.TransactionType, len(types))
	for i, t := range types {
		result[i] = TransactionTypeFromProto(t)
	}
	return result
}

// DecimalFromProto parses a decimal string (empty string is zero)
func DecimalFromProto(s string) (decimal.Decimal, error) {
	if s == "" {
		return decimal.Zero, nil
	}
	return decimal.NewFromString(s)
}

// decimalOrZero parses a decimal string, falling back to zero (used for trusted server output)
func decimalOrZero(s string) decimal.Decimal {
	d, err := DecimalFromProto(s)
	if err != nil {
		return decimal.Zero
	}
	return d
}

// parseUUIDOrNil parses an uuid, falling back to uuid.Nil
func parseUUIDOrNil(s string) uuid.UUID {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func timeFromProto(ts *timestamppb.Timestamp) time.Time {
	if ts == nil {
		return time.Time{}
	}
	return ts.AsTime().UTC()
}

// TransactionInputToProto converts a models.TransactionInput to a transactionpb.TransactionInput
func TransactionInputToProto(t models.TransactionInput) *transactionpb.TransactionInput {
	input := &transactionpb.TransactionInput{
		AccountId:          t.AccountID.String(),
		BrokerId:           t.BrokerID.String(),
		AssetId:            t.AssetID.String(),
		Date:               timestamppb.New(t.Date),
		TransactionType:    TransactionTypeToProto(t.Type),
		Quantity:           t.Quantity.String(),
		Price:              t.Price.String(),
		Currency:           t.Currency,
		Fee:                t.Fee.String(),
		FeeCurrency:        t.FeeCurrency,
		Source:             string(t.Source),
		ExternalId:         t.ExternalID,
		Notes:              t.Notes,
		ExcludeFromBalance: t.ExcludeFromBalance,
	}
	if t.PriceUnit.Valid {
		input.PriceUnit = t.PriceUnit.Decimal.String()
	}
	return input
}

// TransactionInputFromProto converts a transactionpb.TransactionInput to a models.TransactionInput.
// It returns an error code (quantity-invalid, price-invalid, fee-invalid, broker-required, asset-invalid)
// when a field cannot be parsed.
func TransactionInputFromProto(in *transactionpb.TransactionInput) (models.TransactionInput, error) {
	var (
		t   models.TransactionInput
		err error
	)
	if in == nil {
		return t, errInputMissing
	}

	if t.AccountID, err = uuid.Parse(in.GetAccountId()); err != nil {
		return t, models.ErrAccountRequired
	}
	// broker_id is optional: the service fills it from the account
	t.BrokerID = parseUUIDOrNil(in.GetBrokerId())
	// asset_id is optional: empty means the cash of the currency
	if in.GetAssetId() != "" {
		if t.AssetID, err = uuid.Parse(in.GetAssetId()); err != nil {
			return t, models.ErrAssetInvalid
		}
	}
	if in.GetDate() != nil {
		t.Date = in.GetDate().AsTime().UTC()
	}
	t.Type = TransactionTypeFromProto(in.GetTransactionType())
	if t.Quantity, err = DecimalFromProto(in.GetQuantity()); err != nil {
		return t, errQuantityParse
	}
	if t.Price, err = DecimalFromProto(in.GetPrice()); err != nil {
		return t, errPriceParse
	}
	if in.GetPriceUnit() != "" {
		priceUnit, err := decimal.NewFromString(in.GetPriceUnit())
		if err != nil {
			return t, errPriceParse
		}
		t.PriceUnit = decimal.NewNullDecimal(priceUnit)
	}
	if t.Fee, err = DecimalFromProto(in.GetFee()); err != nil {
		return t, errFeeParse
	}
	t.Currency = in.GetCurrency()
	t.FeeCurrency = in.GetFeeCurrency()
	t.Source = models.TransactionSource(in.GetSource())
	t.ExternalID = in.ExternalId
	t.Notes = in.Notes
	t.ExcludeFromBalance = in.GetExcludeFromBalance()
	return t, nil
}

// TransactionToProto converts a models.Transaction to a transactionpb.Transaction
func TransactionToProto(t models.Transaction) *transactionpb.Transaction {
	brokerID := t.BrokerID
	if brokerID == uuid.Nil {
		brokerID = t.Broker.ID
	}
	assetID := t.AssetID
	if assetID == uuid.Nil {
		assetID = t.Asset.ID
	}
	return &transactionpb.Transaction{
		Id:              t.ID.String(),
		UserId:          t.UserID.String(),
		BrokerId:        brokerID.String(),
		Date:            timestamppb.New(t.Date),
		TransactionType: TransactionTypeToProto(t.Type),
		AssetId:         assetID.String(),
		Asset:           AssetToProto(t.Asset),
		Quantity:        t.Quantity.String(),
		Price:           t.Price.String(),
		PriceUnit:       t.PriceUnit.String(),
		Currency:        t.Currency,
		Fee:             t.Fee.String(),
		FeeCurrency:     t.FeeCurrency,
		Source:          string(t.Source),
		ExternalId:      t.ExternalID,
		Notes:           t.Notes,
		CreatedAt:       timestamppb.New(t.CreatedAt),
		UpdatedAt:       timestamppb.New(t.UpdatedAt),
		AccountId:       t.AccountID.String(),
		Account: &transactionpb.AccountSummary{
			Id:   t.Account.ID.String(),
			Name: t.Account.Name,
			Type: string(t.Account.Type),
		},
		ImportId:       uuidPtrToString(t.ImportID),
		ImportFilename: t.ImportFilename,
		SyncRunId:      uuidPtrToString(t.SyncRunID),

		CounterpartyName:     t.CounterpartyName,
		CounterpartyIban:     t.CounterpartyIBAN,
		BankTxCode:           t.BankTxCode,
		BankTxDescription:    t.BankTxDescription,
		MerchantCategoryCode: t.MerchantCategoryCode,
		RemittanceInfo:       t.RemittanceInfo,
		TypeSource:           t.TypeSource,
		PairedTransactionId:  uuidPtrToString(t.PairedTransactionID),
		ExcludeFromBalance:   t.ExcludeFromBalance,
	}
}

// uuidPtrToString converts an optional uuid to an optional string
func uuidPtrToString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

// uuidPtrFromString converts an optional string to an optional uuid (nil when invalid)
func uuidPtrFromString(s *string) *uuid.UUID {
	if s == nil {
		return nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil
	}
	return &id
}

// TransactionFromProto converts a transactionpb.Transaction to a models.Transaction
func TransactionFromProto(t *transactionpb.Transaction) models.Transaction {
	brokerID := parseUUIDOrNil(t.GetBrokerId())
	result := models.Transaction{
		ID:             parseUUIDOrNil(t.GetId()),
		UserID:         parseUUIDOrNil(t.GetUserId()),
		BrokerID:       brokerID,
		Broker:         models.Broker{ID: brokerID},
		AssetID:        parseUUIDOrNil(t.GetAssetId()),
		Date:           timeFromProto(t.GetDate()),
		Type:           TransactionTypeFromProto(t.GetTransactionType()),
		Quantity:       decimalOrZero(t.GetQuantity()),
		Price:          decimalOrZero(t.GetPrice()),
		PriceUnit:      decimalOrZero(t.GetPriceUnit()),
		Currency:       t.GetCurrency(),
		Fee:            decimalOrZero(t.GetFee()),
		FeeCurrency:    t.GetFeeCurrency(),
		Source:         models.TransactionSource(t.GetSource()),
		ExternalID:     t.ExternalId,
		Notes:          t.Notes,
		CreatedAt:      timeFromProto(t.GetCreatedAt()),
		UpdatedAt:      timeFromProto(t.GetUpdatedAt()),
		AccountID:      parseUUIDOrNil(t.GetAccountId()),
		ImportID:       uuidPtrFromString(t.ImportId),
		ImportFilename: t.ImportFilename,
		SyncRunID:      uuidPtrFromString(t.SyncRunId),

		CounterpartyName:     t.CounterpartyName,
		CounterpartyIBAN:     t.CounterpartyIban,
		BankTxCode:           t.BankTxCode,
		BankTxDescription:    t.BankTxDescription,
		MerchantCategoryCode: t.MerchantCategoryCode,
		RemittanceInfo:       t.RemittanceInfo,
		TypeSource:           t.GetTypeSource(),
		PairedTransactionID:  uuidPtrFromString(t.PairedTransactionId),
		ExcludeFromBalance:   t.GetExcludeFromBalance(),
	}
	if a := t.GetAccount(); a != nil {
		result.Account = models.AccountSummary{ID: parseUUIDOrNil(a.GetId()), Name: a.GetName(), Type: models.AccountType(a.GetType())}
	}
	if t.GetAsset() != nil {
		result.Asset = AssetFromProto(t.GetAsset())
	}
	return result
}

// TransactionsToProto converts a slice of models.Transaction to a slice of transactionpb.Transaction
func TransactionsToProto(transactions []models.Transaction) []*transactionpb.Transaction {
	protoTransactions := make([]*transactionpb.Transaction, len(transactions))
	for i, transaction := range transactions {
		protoTransactions[i] = TransactionToProto(transaction)
	}
	return protoTransactions
}

// TransactionsFromProto converts a slice of transactionpb.Transaction to a slice of models.Transaction
func TransactionsFromProto(transactions []*transactionpb.Transaction) []models.Transaction {
	protoTransactions := make([]models.Transaction, len(transactions))
	for i, transaction := range transactions {
		protoTransactions[i] = TransactionFromProto(transaction)
	}
	return protoTransactions
}

// AssetToProto converts a models.Asset to a transactionpb.Asset
func AssetToProto(a models.Asset) *transactionpb.Asset {
	return &transactionpb.Asset{
		Id:            a.ID.String(),
		Symbol:        a.Symbol,
		Name:          a.Name,
		Type:          string(a.Type),
		Isin:          a.ISIN,
		QuoteCurrency: a.QuoteCurrency,
		Exchange:      a.Exchange,
		PriceSource:   string(a.PriceSource),
		PriceSourceId: a.PriceSourceID,
		LastPriceDate: DateToProto(a.LastPriceDate),
		LogoUrl:       a.LogoURL,
		Country:       a.Country,
		Alias:         a.Alias,
		CreatedAt:     timestamppb.New(a.CreatedAt),
		UpdatedAt:     timestamppb.New(a.UpdatedAt),
	}
}

// AssetFromProto converts a transactionpb.Asset to a models.Asset
func AssetFromProto(a *transactionpb.Asset) models.Asset {
	return models.Asset{
		ID:            parseUUIDOrNil(a.GetId()),
		Symbol:        a.GetSymbol(),
		Name:          a.GetName(),
		Type:          models.AssetType(a.GetType()),
		ISIN:          a.Isin,
		QuoteCurrency: a.QuoteCurrency,
		Exchange:      a.Exchange,
		PriceSource:   models.PriceSource(a.GetPriceSource()),
		PriceSourceID: a.PriceSourceId,
		LastPriceDate: DateFromProto(a.LastPriceDate),
		LogoURL:       a.LogoUrl,
		Country:       a.Country,
		Alias:         a.Alias,
		CreatedAt:     timeFromProto(a.GetCreatedAt()),
		UpdatedAt:     timeFromProto(a.GetUpdatedAt()),
	}
}

// AssetsToProto converts a slice of models.Asset
func AssetsToProto(assets []models.Asset) []*transactionpb.Asset {
	result := make([]*transactionpb.Asset, len(assets))
	for i, a := range assets {
		result[i] = AssetToProto(a)
	}
	return result
}

// AssetsFromProto converts a slice of transactionpb.Asset
func AssetsFromProto(assets []*transactionpb.Asset) []models.Asset {
	result := make([]models.Asset, len(assets))
	for i, a := range assets {
		result[i] = AssetFromProto(a)
	}
	return result
}

// AssetInputToProto converts a models.AssetInput
func AssetInputToProto(a models.AssetInput) *transactionpb.AssetInput {
	return &transactionpb.AssetInput{
		Symbol:        a.Symbol,
		Name:          a.Name,
		Type:          string(a.Type),
		Isin:          a.ISIN,
		QuoteCurrency: a.QuoteCurrency,
		Exchange:      a.Exchange,
		PriceSource:   string(a.PriceSource),
		PriceSourceId: a.PriceSourceID,
		LogoUrl:       a.LogoURL,
		Country:       a.Country,
	}
}

// AssetInputFromProto converts a transactionpb.AssetInput
func AssetInputFromProto(a *transactionpb.AssetInput) models.AssetInput {
	return models.AssetInput{
		Symbol:        a.GetSymbol(),
		Name:          a.GetName(),
		Type:          models.AssetType(a.GetType()),
		ISIN:          a.Isin,
		QuoteCurrency: a.QuoteCurrency,
		Exchange:      a.Exchange,
		PriceSource:   models.PriceSource(a.GetPriceSource()),
		PriceSourceID: a.PriceSourceId,
		LogoURL:       a.LogoUrl,
		Country:       a.Country,
	}
}

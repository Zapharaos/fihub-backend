package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/go-spit"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

const (
	// profileExportVersion is the version of the profile bundle format
	profileExportVersion = 1
	// maxExportIDs is the maximum number of ids of an export request
	maxExportIDs = 500
	// maxProfileImportBytes is the maximum size of an imported profile bundle
	maxProfileImportBytes = 32 << 20
)

var (
	errExportIDInvalid      = errors.New("id-invalid")
	errExportIncludeInvalid = errors.New("export-include-invalid")
	errProfileInvalid       = errors.New("profile-invalid")
)

// profileSections are the sections of a profile bundle, in order
var profileSections = []string{"brokers", "accounts", "assets", "transactions"}

// positionExportPresets are the columns of the positions export (amounts in the base currency unless stated)
var positionExportPresets = map[string][]string{
	exportPresetFull: {"asset_symbol", "asset_name", "asset_type", "accounts", "quantity", "currency", "average_cost", "price",
		"cost_basis", "market_value", "unrealized_pnl", "unrealized_pnl_percent", "realized_pnl", "income", "fees", "weight"},
	"compact": {"asset_symbol", "asset_name", "quantity", "average_cost", "market_value", "unrealized_pnl", "unrealized_pnl_percent"},
	// tax: what a tax return needs (cost basis, realized gains, income, fees)
	"tax": {"asset_symbol", "asset_name", "asset_type", "accounts", "quantity", "currency", "average_cost", "cost_basis", "realized_pnl", "income", "fees"},
}

// parseIDs parses the repeatable / comma separated id parameter (nil: every row)
func parseIDs(values []string) (map[uuid.UUID]bool, error) {
	list := splitList(values)
	if len(list) == 0 {
		return nil, nil
	}
	if len(list) > maxExportIDs {
		return nil, errExportIDInvalid
	}
	ids := make(map[uuid.UUID]bool, len(list))
	for _, value := range list {
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, errExportIDInvalid
		}
		ids[id] = true
	}
	return ids, nil
}

// ExportPositions godoc
//
// @Id 				ExportPositions
//
// @Summary 		Export the positions
// @Description 	Exports the positions held (see GetPortfolioPositions) as a CSV, XLSX or JSON file: one row per asset over the
// @Description 	selected accounts, with the quantity, the PRU and price (cost currency of the asset), the cost basis, the market
// @Description 	value and the P&L (base currency), the income, fees and weight. Same format options as the transactions export.
// @Description 	Columns: asset_symbol, asset_name, asset_type, accounts, quantity, currency, average_cost, price, cost_basis,
// @Description 	market_value, unrealized_pnl, unrealized_pnl_percent, realized_pnl, income, fees, weight (preset full; preset
// @Description 	compact: asset_symbol, asset_name, quantity, average_cost, market_value, unrealized_pnl, unrealized_pnl_percent; preset
// @Description 	tax: asset_symbol, asset_name, asset_type, accounts, quantity, currency, average_cost, cost_basis, realized_pnl, income, fees)
// @Description 	and, on request only, asset_id.
// @Description 	transactions=true adds the transactions of the same accounts and assets (columns: tx_preset / tx_columns, as in
// @Description 	ExportTransactions; period: from / to): a second sheet in XLSX, {"positions": [...], "transactions": [...]} in JSON.
// @Description 	CSV holds a single table: export the transactions with ExportTransactions instead.
// @Tags 			Export
// @Produce 		text/csv
// @Produce 		application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Produce 		json
// @Param 			format 		query 	string 		true 	"csv | xlsx | json" Enums(csv, xlsx, json)
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable; default: all)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts" collectionFormat(multi)
// @Param 			asset_id 	query 	[]string 	false 	"asset ids (repeatable; default: all)" collectionFormat(multi)
// @Param 			date 		query 	string 		false 	"day (YYYY-MM-DD, default: the last snapshot day)"
// @Param 			preset 		query 	string 		false 	"columns preset: full (default) | compact | tax" Enums(full, compact, tax)
// @Param 			columns 	query 	[]string 	false 	"exported columns, in order (overrides preset)" collectionFormat(multi)
// @Param 			delimiter 	query 	string 		false 	"CSV delimiter: comma | semicolon | tab | pipe"
// @Param 			decimal_separator query string false 	"CSV decimal separator: dot (default) | comma"
// @Param 			header 		query 	bool 		false 	"write the header row (default true)"
// @Param 			lang 		query 	string 		false 	"language of the headers (en | fr)"
// @Param 			transactions query 	bool 		false 	"add the transactions (XLSX and JSON only)"
// @Param 			tx_preset 	query 	string 		false 	"transactions columns preset: full (default) | compact | tax" Enums(full, compact, tax)
// @Param 			tx_columns 	query 	[]string 	false 	"exported transactions columns, in order (overrides tx_preset)" collectionFormat(multi)
// @Param 			from 		query 	string 		false 	"transactions from this day (YYYY-MM-DD)"
// @Param 			to 			query 	string 		false 	"transactions until this day (YYYY-MM-DD)"
// @Security 		Bearer
// @Success 		200 {file} 		file 						"positions-YYYYMMDD.csv|xlsx|json"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (id-invalid, format-invalid, export-preset-invalid, export-columns-invalid, ...)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/export/positions [get]
func ExportPositions(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	options, err := parseExportOptionsFor(r, positionExportPresets, []string{"asset_id"})
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	query := r.URL.Query()
	assetIDs, err := parseIDs(query["asset_id"])
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	response, err := clients.C().Portfolio().GetPositions(r.Context(), &portfoliopb.GetPositionsRequest{
		UserId: userID, AccountIds: splitList(query["account_id"]), BrokerIds: splitList(query["broker_id"]), Date: query.Get("date"),
	})
	if err != nil {
		portfolioError(w, r, err, "Export positions")
		return
	}
	positions := mappers.PortfolioPositionsFromProto(response)

	var rows []map[string]string
	for _, p := range positions.Positions {
		if id, err := uuid.Parse(p.AssetID); err == nil && assetIDs != nil && !assetIDs[id] {
			continue
		}
		rows = append(rows, positionExportRow(p))
	}
	positionsSheet := i18n.T(options.Lang, "export.sheet.positions", "Positions", nil)
	var content []byte
	truncated := false
	if withTransactions, _ := strconv.ParseBool(query.Get("transactions")); withTransactions {
		content, truncated, err = buildPositionsWithTransactions(w, r, userID, rows, options, positionsSheet)
		if err != nil || content == nil {
			return
		}
	} else if content, err = buildExport(rows, options, positionsSheet); err != nil {
		render.Error(w, r, err, "Export positions")
		return
	}
	if truncated {
		w.Header().Set(HeaderExportTruncated, "true")
	}
	day := positions.Date
	if day == "" {
		day = time.Now().UTC().Format(time.DateOnly)
	}
	what := i18n.T(options.Lang, "export.filename.positions", "positions", nil)
	if withTransactions, _ := strconv.ParseBool(query.Get("transactions")); withTransactions {
		what = i18n.T(options.Lang, "export.filename.positions-transactions", "positions-transactions", nil)
	}
	filename := exportFileName(options.Format, what,
		exportScope(options.Lang, rows, "accounts", len(splitList(query["account_id"]))+len(splitList(query["broker_id"])), "accounts"),
		exportScope(options.Lang, rows, "asset_symbol", len(assetIDs), "assets"),
		day)
	writeExportFile(w, filename, options.Format, content)
}

// buildPositionsWithTransactions builds the positions export with the transactions of the request (XLSX: two sheets,
// JSON: one object). On error it answers the request and returns a nil content.
func buildPositionsWithTransactions(w http.ResponseWriter, r *http.Request, userID string, positions []map[string]string,
	options exportOptions, positionsSheet string) ([]byte, bool, error) {
	query := r.URL.Query()
	if options.Format == exportFormatCSV {
		render.BadRequest(w, r, models.ErrFormatInvalid)
		return nil, false, nil
	}
	txOptions := options
	var err error
	if txOptions.Columns, err = parseExportColumns(query.Get("tx_preset"), query["tx_columns"], transactionExportPresets,
		transactionExportExtraKeys); err != nil {
		render.BadRequest(w, r, err)
		return nil, false, nil
	}
	request, err := parseTransactionsQuery(r, userID)
	if err != nil {
		render.BadRequest(w, r, err)
		return nil, false, nil
	}
	request.Page = 1
	request.PageSize = models.MaxExportRows
	response, err := clients.C().Transaction().ListTransactions(r.Context(), request)
	if err != nil {
		zap.L().Error("List transactions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return nil, false, nil
	}
	transactions, ok := withBrokers(w, r, response.GetTransactions())
	if !ok {
		return nil, false, nil
	}
	txRows := transactionRows(transactions)
	truncated := response.GetTotal() > int64(len(transactions))

	var content []byte
	if options.Format == exportFormatXLSX {
		content, err = writeExportXLSX([]spit.Spreadsheet{
			spit.NewSpreadsheetExcelize(positionsSheet, exportTable(positions, options)),
			spit.NewSpreadsheetExcelize(i18n.T(options.Lang, "export.sheet.transactions", "Transactions", nil), exportTable(txRows, txOptions)),
		})
	} else {
		var positionsJSON, transactionsJSON []byte
		if positionsJSON, err = buildExport(positions, options, ""); err == nil {
			if transactionsJSON, err = buildExport(txRows, txOptions, ""); err == nil {
				content, err = json.Marshal(map[string]json.RawMessage{"positions": positionsJSON, "transactions": transactionsJSON})
			}
		}
	}
	if err != nil {
		render.Error(w, r, err, "Export positions")
		return nil, false, err
	}
	return content, truncated, nil
}

// positionExportRow returns the text values of a position by column key
func positionExportRow(p models.PortfolioPosition) map[string]string {
	accounts := make([]string, len(p.Accounts))
	for i, a := range p.Accounts {
		accounts[i] = a.AccountName
	}
	return map[string]string{
		"asset_id": p.AssetID, "asset_symbol": p.Symbol, "asset_name": p.Name, "asset_type": p.AssetType,
		"accounts": strings.Join(accounts, ", "), "quantity": p.Quantity, "currency": p.Currency, "average_cost": p.AverageCost,
		"price": p.Price, "cost_basis": p.CostBasis, "market_value": p.MarketValue, "unrealized_pnl": p.UnrealizedPnl,
		"unrealized_pnl_percent": p.UnrealizedPnlPercent, "realized_pnl": p.RealizedPnl, "income": p.Income, "fees": p.Fees,
		"weight": p.Weight,
	}
}

// writeExportFile writes an export file as an attachment
func writeExportFile(w http.ResponseWriter, filename, format string, content []byte) {
	w.Header().Set("Content-Type", exportContentTypes[format])
	setAttachment(w, filename)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(content); err != nil {
		zap.L().Warn("Write export", zap.Error(err))
	}
}

// listAccounts lists every account of the user (archived included) with its broker
func listAccounts(ctx context.Context, userID string) ([]models.Account, error) {
	response, err := clients.C().Transaction().ListAccounts(ctx, &transactionpb.ListAccountsRequest{UserId: userID})
	if err != nil {
		return nil, err
	}
	brokers, err := brokersByID(ctx)
	if err != nil {
		return nil, err
	}
	accounts := mappers.AccountsFromProto(response.GetAccounts())
	for i := range accounts {
		if b, ok := brokers[accounts[i].BrokerID]; ok {
			accounts[i].Broker = b
		}
	}
	return accounts, nil
}

// brokersByID returns every broker (disabled included) by id
func brokersByID(ctx context.Context) (map[uuid.UUID]models.Broker, error) {
	response, err := clients.C().Broker().ListBrokers(ctx, &brokerpb.ListBrokersRequest{EnabledOnly: false})
	if err != nil {
		return nil, err
	}
	brokers := map[uuid.UUID]models.Broker{}
	for _, b := range mappers.BrokersFromProto(response.GetBrokers()) {
		brokers[b.ID] = b
	}
	return brokers, nil
}

// listUserTransactions lists the first MaxExportRows transactions of the user (only those of the accounts when given)
func listUserTransactions(ctx context.Context, userID string, accountIDs []string) ([]models.Transaction, error) {
	response, err := clients.C().Transaction().ListTransactions(ctx, &transactionpb.ListTransactionsRequest{
		UserId: userID, AccountIds: accountIDs, Page: 1, PageSize: models.MaxExportRows,
	})
	if err != nil {
		return nil, err
	}
	return mappers.TransactionsFromProto(response.GetTransactions()), nil
}

// getAssets gets assets by id, in the order of the ids
func getAssets(ctx context.Context, ids []uuid.UUID) ([]models.Asset, error) {
	assets := make([]models.Asset, 0, len(ids))
	for _, id := range ids {
		response, err := clients.C().Transaction().GetAsset(ctx, &transactionpb.GetAssetRequest{Id: id.String()})
		if err != nil {
			return nil, err
		}
		assets = append(assets, mappers.AssetFromProto(response.GetAsset()))
	}
	return assets, nil
}

// transactionAssetIDs returns the distinct assets of transactions, in order of appearance
func transactionAssetIDs(transactions []models.Transaction) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, t := range transactions {
		if !seen[t.AssetID] {
			seen[t.AssetID] = true
			ids = append(ids, t.AssetID)
		}
	}
	return ids
}

// ProfileBroker is a broker of a profile bundle (matched by name on import)
type ProfileBroker struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ProfileAccount is an account of a profile bundle (its broker is matched by name on import, then by broker_id)
type ProfileAccount struct {
	ID     uuid.UUID `json:"id"`
	Broker string    `json:"broker"`
	models.AccountInput
}

// ProfileAsset is an asset of a profile bundle (an existing asset is reused on import)
type ProfileAsset struct {
	ID uuid.UUID `json:"id"`
	models.AssetInput
}

// ProfileExport is a profile bundle: the brokers, accounts, assets and transactions of a user
type ProfileExport struct {
	Version      int                       `json:"version"`
	ExportedAt   time.Time                 `json:"exported_at"`
	Brokers      []ProfileBroker           `json:"brokers,omitempty"`
	Accounts     []ProfileAccount          `json:"accounts,omitempty"`
	Assets       []ProfileAsset            `json:"assets,omitempty"`
	Transactions []models.TransactionInput `json:"transactions,omitempty"`
}

// parseInclude parses the include parameter (default: every section)
func parseInclude(values []string) (map[string]bool, error) {
	include := map[string]bool{}
	list := splitList(values)
	if len(list) == 0 {
		list = profileSections
	}
	for _, section := range list {
		section = strings.ToLower(section)
		if !strings.Contains(","+strings.Join(profileSections, ",")+",", ","+section+",") {
			return nil, errExportIncludeInvalid
		}
		include[section] = true
	}
	return include, nil
}

// ExportProfile godoc
//
// @Id 				ExportProfile
//
// @Summary 		Export the profile
// @Description 	Exports the user's profile as a JSON bundle (brokers, accounts, assets, transactions) that ImportProfile reads
// @Description 	back: a backup, or a move to another server. include selects the sections; broker_id, account_id and asset_id
// @Description 	restrict each level (see GetExportTree): the accounts of the selected brokers and accounts, the transactions of
// @Description 	these accounts on the selected assets, the assets of these transactions. Without account_id but with broker_id,
// @Description 	the brokers are the selected ones; without both, the brokers of the exported accounts. At most 50 000 transactions.
// @Tags 			Export
// @Produce 		json
// @Param 			include 	query 	[]string 	false 	"sections: brokers, accounts, assets, transactions (default: all)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable or comma separated; default: all)" collectionFormat(multi)
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable or comma separated; default: all)" collectionFormat(multi)
// @Param 			asset_id 	query 	[]string 	false 	"asset ids (repeatable or comma separated; default: all)" collectionFormat(multi)
// @Security 		Bearer
// @Success 		200 {object} 	handlers.ProfileExport 		"profile-YYYYMMDD.json"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (export-include-invalid, id-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/export/profile [get]
func ExportProfile(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	query := r.URL.Query()
	include, err := parseInclude(query["include"])
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	var filters [3]map[uuid.UUID]bool
	for i, name := range []string{"broker_id", "account_id", "asset_id"} {
		if filters[i], err = parseIDs(query[name]); err != nil {
			render.BadRequest(w, r, err)
			return
		}
	}

	bundle, err := buildProfileExport(r.Context(), userID, filters[0], filters[1], filters[2])
	if err != nil {
		zap.L().Error("Export profile", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	content, err := json.MarshalIndent(bundle.only(include), "", "  ")
	if err != nil {
		render.Error(w, r, err, "Export profile")
		return
	}
	writeExportFile(w, exportFileName(exportFormatJSON, i18n.T(i18n.Negotiate(r), "export.filename.backup", "backup", nil),
		time.Now().UTC().Format(time.DateOnly)), exportFormatJSON, content)
}

// only returns the bundle with the included sections only
func (p ProfileExport) only(include map[string]bool) ProfileExport {
	if !include["brokers"] {
		p.Brokers = nil
	}
	if !include["accounts"] {
		p.Accounts = nil
	}
	if !include["assets"] {
		p.Assets = nil
	}
	if !include["transactions"] {
		p.Transactions = nil
	}
	return p
}

// buildProfileExport builds the full bundle of the selection
func buildProfileExport(ctx context.Context, userID string, brokerIDs, accountIDs, assetIDs map[uuid.UUID]bool) (ProfileExport, error) {
	bundle := ProfileExport{Version: profileExportVersion, ExportedAt: time.Now().UTC()}

	accounts, err := listAccounts(ctx, userID)
	if err != nil {
		return bundle, err
	}
	var selectedIDs []string
	usedBrokers := map[uuid.UUID]bool{}
	for _, a := range accounts {
		if (accountIDs != nil && !accountIDs[a.ID]) || (brokerIDs != nil && !brokerIDs[a.BrokerID]) {
			continue
		}
		selectedIDs = append(selectedIDs, a.ID.String())
		usedBrokers[a.BrokerID] = true
		input := models.AccountInput{BrokerID: a.BrokerID, Name: a.Name, Type: a.Type, Currency: a.Currency,
			ExternalRef: a.ExternalRef, Archived: a.Archived, TrackCash: a.TrackCash}
		if a.OpenedAt != nil {
			openedAt := a.OpenedAt.Format(time.DateOnly)
			input.OpenedAt = &openedAt
		}
		bundle.Accounts = append(bundle.Accounts, ProfileAccount{ID: a.ID, Broker: a.Broker.Name, AccountInput: input})
	}

	userBrokers, err := clients.C().Broker().ListUserBrokers(ctx, &brokerpb.ListUserBrokersRequest{UserId: userID})
	if err != nil {
		return bundle, err
	}
	for _, user := range userBrokers.GetUserBrokers() {
		b := mappers.BrokerUserFromProto(user).Broker
		keep := usedBrokers[b.ID] // the brokers of the exported accounts
		if accountIDs == nil {
			// no account selection: the selected brokers (with or without account), or every broker
			keep = brokerIDs == nil || brokerIDs[b.ID]
		}
		if keep {
			bundle.Brokers = append(bundle.Brokers, ProfileBroker{ID: b.ID, Name: b.Name})
			delete(usedBrokers, b.ID)
		}
	}
	// the brokers of exported accounts the user does not follow (e.g. a bank connection)
	for _, a := range accounts {
		if usedBrokers[a.BrokerID] && (brokerIDs == nil || brokerIDs[a.BrokerID]) {
			bundle.Brokers = append(bundle.Brokers, ProfileBroker{ID: a.BrokerID, Name: a.Broker.Name})
			delete(usedBrokers, a.BrokerID)
		}
	}

	if len(selectedIDs) == 0 {
		return bundle, nil
	}
	transactions, err := listUserTransactions(ctx, userID, selectedIDs)
	if err != nil {
		return bundle, err
	}
	kept := transactions[:0]
	for _, t := range transactions {
		if assetIDs == nil || assetIDs[t.AssetID] {
			kept = append(kept, t)
		}
	}
	for _, t := range kept {
		bundle.Transactions = append(bundle.Transactions, models.TransactionInput{
			AccountID: t.AccountID, AssetID: t.AssetID, Date: t.Date, Type: t.Type, Quantity: t.Quantity, Price: t.Price,
			PriceUnit: decimal.NewNullDecimal(t.PriceUnit), Currency: t.Currency, Fee: t.Fee, FeeCurrency: t.FeeCurrency,
			Notes: t.Notes, ExcludeFromBalance: t.ExcludeFromBalance,
		})
	}
	assets, err := getAssets(ctx, transactionAssetIDs(kept))
	if err != nil {
		return bundle, err
	}
	for _, a := range assets {
		bundle.Assets = append(bundle.Assets, ProfileAsset{ID: a.ID, AssetInput: models.AssetInput{
			Symbol: a.Symbol, Name: a.Name, Type: a.Type, ISIN: a.ISIN, QuoteCurrency: a.QuoteCurrency, Exchange: a.Exchange,
			PriceSource: a.PriceSource, PriceSourceID: a.PriceSourceID, Country: a.Country,
		}})
	}
	return bundle, nil
}

// ExportTreeAsset is an asset traded in an account
type ExportTreeAsset struct {
	ID      uuid.UUID `json:"id"`
	Symbol  string    `json:"symbol"`
	Name    string    `json:"name"`
	LogoURL *string   `json:"logo_url"`
}

// ExportTreeAccount is an account with the assets of its transactions
type ExportTreeAccount struct {
	ID       uuid.UUID         `json:"id"`
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Archived bool              `json:"archived"`
	Assets   []ExportTreeAsset `json:"assets"`
}

// ExportTreeBroker is a broker of the user with its accounts
type ExportTreeBroker struct {
	ID       uuid.UUID           `json:"id"`
	Name     string              `json:"name"`
	ImageID  *string             `json:"image_id"`
	Accounts []ExportTreeAccount `json:"accounts"`
}

// GetExportTree godoc
//
// @Id 				GetExportTree
//
// @Summary 		Get the export tree
// @Description 	Returns the user's brokers, their accounts (archived included) and the assets of each account's transactions,
// @Description 	to pick what to export.
// @Tags 			Export
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {array} 	handlers.ExportTreeBroker 	"brokers"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/export/tree [get]
func GetExportTree(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	tree, err := buildExportTree(r.Context(), userID)
	if err != nil {
		zap.L().Error("Export tree", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, tree)
}

func buildExportTree(ctx context.Context, userID string) ([]ExportTreeBroker, error) {
	userBrokers, err := clients.C().Broker().ListUserBrokers(ctx, &brokerpb.ListUserBrokersRequest{UserId: userID})
	if err != nil {
		return nil, err
	}
	accounts, err := listAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	transactions, err := listUserTransactions(ctx, userID, nil)
	if err != nil {
		return nil, err
	}
	assets, err := getAssets(ctx, transactionAssetIDs(transactions))
	if err != nil {
		return nil, err
	}
	assetByID := map[uuid.UUID]models.Asset{}
	for _, a := range assets {
		assetByID[a.ID] = a
	}
	// the assets of each account, in order of appearance
	accountAssets := map[uuid.UUID][]ExportTreeAsset{}
	seen := map[[2]uuid.UUID]bool{}
	for _, t := range transactions {
		if key := [2]uuid.UUID{t.AccountID, t.AssetID}; !seen[key] {
			seen[key] = true
			a := assetByID[t.AssetID]
			accountAssets[t.AccountID] = append(accountAssets[t.AccountID], ExportTreeAsset{ID: a.ID, Symbol: a.Symbol, Name: a.Name, LogoURL: a.LogoURL})
		}
	}

	tree := []ExportTreeBroker{}
	index := map[uuid.UUID]int{}
	for _, user := range userBrokers.GetUserBrokers() {
		b := mappers.BrokerUserFromProto(user).Broker
		index[b.ID] = len(tree)
		node := ExportTreeBroker{ID: b.ID, Name: b.Name, Accounts: []ExportTreeAccount{}}
		if b.ImageID.Valid {
			id := b.ImageID.UUID.String()
			node.ImageID = &id
		}
		tree = append(tree, node)
	}
	for _, a := range accounts {
		i, ok := index[a.BrokerID]
		if !ok {
			// an account at a broker the user does not follow (e.g. a bank connection): its broker is added
			i = len(tree)
			index[a.BrokerID] = i
			node := ExportTreeBroker{ID: a.BrokerID, Name: a.Broker.Name, Accounts: []ExportTreeAccount{}}
			if a.Broker.ImageID.Valid {
				id := a.Broker.ImageID.UUID.String()
				node.ImageID = &id
			}
			tree = append(tree, node)
		}
		assets := accountAssets[a.ID]
		if assets == nil {
			assets = []ExportTreeAsset{}
		}
		tree[i].Accounts = append(tree[i].Accounts, ExportTreeAccount{ID: a.ID, Name: a.Name, Type: string(a.Type), Archived: a.Archived, Assets: assets})
	}
	return tree, nil
}

// ProfileImportResult is the result of a profile import
type ProfileImportResult struct {
	BrokersAdded        int      `json:"brokers_added"`
	AccountsCreated     int      `json:"accounts_created"`
	AccountsExisting    int      `json:"accounts_existing"`
	AssetsCreated       int      `json:"assets_created"`
	AssetsExisting      int      `json:"assets_existing"`
	TransactionsCreated int      `json:"transactions_created"`
	TransactionsSkipped int      `json:"transactions_skipped"`
	Errors              []string `json:"errors"`
}

// ImportProfile godoc
//
// @Id 				ImportProfile
//
// @Summary 		Import a profile
// @Description 	Imports a profile bundle (from ExportProfile). include selects the imported sections. Brokers are matched by name
// @Description 	(they must exist on this instance) and added to the user's brokers; assets are created or reused when they exist;
// @Description 	accounts are created, or reused when the user has an account of the same name at the broker. Transactions are only
// @Description 	created in the accounts this import created (re-importing a bundle creates no duplicate). Rows in error are skipped
// @Description 	and listed in errors.
// @Tags 			Import
// @Accept 			json
// @Produce 		json
// @Param 			include 	query 	[]string 				false 	"sections: brokers, accounts, assets, transactions (default: all)" collectionFormat(multi)
// @Param 			profile 	body 	handlers.ProfileExport 	true 	"profile bundle"
// @Security 		Bearer
// @Success 		200 {object} 	handlers.ProfileImportResult 	"result"
// @Failure 		400 {object} 	render.ErrorResponse 			"Bad Request (export-include-invalid, profile-invalid)"
// @Failure 		401 {string} 	string 							"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 			"Internal Server Error"
// @Router /api/v1/import/profile [post]
func ImportProfile(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	include, err := parseInclude(r.URL.Query()["include"])
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	var bundle ProfileExport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProfileImportBytes)).Decode(&bundle); err != nil ||
		bundle.Version != profileExportVersion || len(bundle.Transactions) > models.MaxExportRows {
		render.BadRequest(w, r, errProfileInvalid)
		return
	}

	result, err := importProfile(r.Context(), userID, bundle, include)
	if err != nil {
		zap.L().Error("Import profile", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, result)
}

// importProfile imports a bundle: returns an error only when nothing can be imported (the rows in error are skipped)
func importProfile(ctx context.Context, userID string, bundle ProfileExport, include map[string]bool) (ProfileImportResult, error) {
	result := ProfileImportResult{Errors: []string{}}

	brokers, err := brokersByID(ctx)
	if err != nil {
		return result, err
	}
	brokerByName := map[string]uuid.UUID{}
	for id, b := range brokers {
		brokerByName[strings.ToLower(strings.TrimSpace(b.Name))] = id
	}
	userBrokers, err := clients.C().Broker().ListUserBrokers(ctx, &brokerpb.ListUserBrokersRequest{UserId: userID})
	if err != nil {
		return result, err
	}
	linked := map[uuid.UUID]bool{}
	for _, user := range userBrokers.GetUserBrokers() {
		linked[mappers.BrokerUserFromProto(user).Broker.ID] = true
	}
	// resolveBroker finds a broker by name, then by id, and adds it to the user's brokers
	resolveBroker := func(name string, id uuid.UUID) (uuid.UUID, bool) {
		found, ok := brokerByName[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			if _, ok = brokers[id]; !ok {
				result.Errors = append(result.Errors, "broker not found: "+name)
				return uuid.Nil, false
			}
			found = id
		}
		if !linked[found] {
			if _, err := clients.C().Broker().CreateBrokerUser(ctx, &brokerpb.CreateBrokerUserRequest{UserId: userID, BrokerId: found.String()}); err != nil {
				result.Errors = append(result.Errors, "broker "+name+": "+err.Error())
				return uuid.Nil, false
			}
			linked[found] = true
			result.BrokersAdded++
		}
		return found, true
	}

	if include["brokers"] {
		for _, b := range bundle.Brokers {
			resolveBroker(b.Name, b.ID)
		}
	}

	// assets: bundle id -> id on this instance
	assetIDs := map[uuid.UUID]uuid.UUID{}
	if include["assets"] {
		for _, a := range bundle.Assets {
			input := a.AssetInput
			input.LogoURL = nil // only the administrators set the logos
			response, err := clients.C().Transaction().CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: mappers.AssetInputToProto(input)})
			if existing, ok := existingAssetFromError(err); ok {
				assetIDs[a.ID] = existing.ID
				result.AssetsExisting++
			} else if err != nil {
				result.Errors = append(result.Errors, "asset "+a.Symbol+": "+err.Error())
			} else {
				assetIDs[a.ID] = mappers.AssetFromProto(response.GetAsset()).ID
				result.AssetsCreated++
			}
		}
	}

	// accounts: bundle id -> id on this instance; created holds the accounts created by this import
	accountIDs := map[uuid.UUID]uuid.UUID{}
	created := map[uuid.UUID]bool{}
	if include["accounts"] {
		accounts, err := listAccounts(ctx, userID)
		if err != nil {
			return result, err
		}
		existing := map[string]uuid.UUID{}
		for _, a := range accounts {
			existing[a.BrokerID.String()+"/"+strings.ToLower(strings.TrimSpace(a.Name))] = a.ID
		}
		for _, a := range bundle.Accounts {
			brokerID, ok := resolveBroker(a.Broker, a.BrokerID)
			if !ok {
				continue
			}
			if id, ok := existing[brokerID.String()+"/"+strings.ToLower(strings.TrimSpace(a.Name))]; ok {
				accountIDs[a.ID] = id
				result.AccountsExisting++
				continue
			}
			input := a.AccountInput
			input.BrokerID = brokerID
			response, err := clients.C().Transaction().CreateAccount(ctx, &transactionpb.CreateAccountRequest{UserId: userID, Input: mappers.AccountInputToProto(input)})
			if err != nil {
				result.Errors = append(result.Errors, "account "+a.Name+": "+err.Error())
				continue
			}
			id := mappers.AccountFromProto(response.GetAccount()).ID
			accountIDs[a.ID], created[id] = id, true
			result.AccountsCreated++
		}
	}

	if include["transactions"] {
		for _, t := range bundle.Transactions {
			accountID, assetID := accountIDs[t.AccountID], assetIDs[t.AssetID]
			if !created[accountID] || assetID == uuid.Nil {
				result.TransactionsSkipped++
				continue
			}
			t.AccountID, t.AssetID, t.Source, t.ExternalID = accountID, assetID, models.SourceManual, nil
			if _, err := clients.C().Transaction().CreateTransaction(ctx, &transactionpb.CreateTransactionRequest{UserId: userID, Input: mappers.TransactionInputToProto(t)}); err != nil {
				result.Errors = append(result.Errors, "transaction "+t.Date.Format(time.DateOnly)+": "+err.Error())
				result.TransactionsSkipped++
				continue
			}
			result.TransactionsCreated++
		}
	}
	return result, nil
}

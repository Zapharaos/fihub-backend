package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/audit"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/transactionimport"
	"github.com/Zapharaos/go-spit"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ImportResult summarizes an import run (or its preview)
type ImportResult struct {
	DryRun     bool                            `json:"dry_run"`
	Mapping    transactionimport.ColumnMapping `json:"mapping"`
	TotalRows  int                             `json:"total_rows"`
	ValidRows  int                             `json:"valid_rows"`
	ErrorRows  int                             `json:"error_rows"`
	Duplicates int                             `json:"duplicates"`
	Created    int                             `json:"created"`
	// NewBrokers lists the brokers of the file that are not linked to the user yet (linked on import)
	NewBrokers []string `json:"new_brokers"`
	// NewAssets lists the assets of the file that do not exist yet (created on import)
	NewAssets []string                `json:"new_assets"`
	Rows      []transactionimport.Row `json:"rows"`
}

// importBroker is a broker of the catalog usable by the import
type importBroker struct {
	id     uuid.UUID
	name   string
	linked bool
}

// importAsset is the resolution of the asset of a row
type importAsset struct {
	id    uuid.UUID
	isNew bool
	input models.AssetInput
	err   string
}

// ImportTransactions godoc
//
//	@Id				ImportTransactions
//
//	@Summary		Import transactions from a spreadsheet
//	@Description	Imports transactions from a CSV or XLSX file (multipart field "file", max 5 MB / 2000 rows). Columns are matched by field key or by the export's localized headers (an export can be re-imported as is); date, type, broker, price and the asset (symbol or ISIN) are required.
//	@Description	Brokers are matched by name among the brokers of the catalog (those not linked to the user yet are linked); assets are matched by ISIN then symbol and created when unknown. With dry_run=true nothing is created: the response previews every row (parsed values, errors, duplicates) and the brokers and assets that would be created.
//	@Description	Rows already imported (same external id, or same content for the same broker) are skipped unless skip_duplicates=false.
//	@Tags			Transactions
//	@Accept			mpfd
//	@Produce		json
//	@Security		Bearer
//	@Param			file			formData	file	true	"CSV or XLSX file"
//	@Param			dry_run			query		boolean	false	"preview only, create nothing (default false)"
//	@Param			skip_duplicates	query		boolean	false	"skip the rows that look like existing transactions (default true)"
//	@Success		200				{object}	handlers.ImportResult	"import result (or preview)"
//	@Failure		400				{object}	render.ErrorResponse	"Bad Request (file-required, import-empty-file, import-too-many-rows, import-not-utf8, import-unreadable-file)"
//	@Failure		401				{string}	string					"Permission denied"
//	@Failure		413				{object}	render.ErrorResponse	"Payload Too Large"
//	@Failure		415				{object}	render.ErrorResponse	"Unsupported Media Type (import-unsupported-format)"
//	@Failure		500				{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/transaction/import [post]
func ImportTransactions(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	dryRun, skipDuplicates := false, true
	for name, target := range map[string]*bool{"dry_run": &dryRun, "skip_duplicates": &skipDuplicates} {
		if value := r.URL.Query().Get(name); value != "" {
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				render.BadRequest(w, r, errors.New("argument-invalid"))
				return
			}
			*target = parsed
		}
	}
	if dryRun {
		// A preview changes nothing: it is not an audited action
		audit.Skip(r)
	}

	// Leave headroom for the multipart envelope; the exact cap is checked below
	r.Body = http.MaxBytesReader(w, r.Body, transactionimport.MaxFileBytes+1<<20)
	if err := r.ParseMultipartForm(transactionimport.MaxFileBytes + 1<<20); err != nil {
		render.TooLarge(w, r, errors.New("file-too-large"))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		render.BadRequest(w, r, errors.New("file-required"))
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, transactionimport.MaxFileBytes+1))
	if err != nil {
		render.Error(w, r, err, "Import transactions")
		return
	}
	if len(data) > transactionimport.MaxFileBytes {
		render.TooLarge(w, r, errors.New("file-too-large"))
		return
	}

	sheet, err := transactionimport.Read(data, header.Filename)
	if err != nil {
		switch {
		case errors.Is(err, transactionimport.ErrUnsupportedFormat):
			render.UnsupportedMediaType(w, r, err)
		case errors.Is(err, transactionimport.ErrEmptyFile), errors.Is(err, transactionimport.ErrTooManyRows),
			errors.Is(err, transactionimport.ErrNotUTF8), errors.Is(err, transactionimport.ErrUnreadableFile):
			render.BadRequest(w, r, err)
		default:
			render.Error(w, r, err, "Import transactions")
		}
		return
	}

	result, err := runImport(r.Context(), userID, sheet, dryRun, skipDuplicates)
	if err != nil {
		zap.L().Error("Import transactions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	audit.Annotate(r, "file", header.Filename)
	audit.Annotate(r, "total_rows", result.TotalRows)
	audit.Annotate(r, "created", result.Created)
	audit.Annotate(r, "error_rows", result.ErrorRows)
	audit.Annotate(r, "duplicates", result.Duplicates)
	render.JSON(w, r, result)
}

// runImport parses, validates and (unless dryRun) imports the sheet for a user
func runImport(ctx context.Context, userID string, sheet transactionimport.Sheet, dryRun, skipDuplicates bool) (ImportResult, error) {
	mapping := transactionimport.MapColumns(sheet.Headers)
	result := ImportResult{
		DryRun: dryRun, Mapping: mapping, NewBrokers: []string{}, NewAssets: []string{}, Rows: []transactionimport.Row{},
	}
	if len(mapping.Missing) > 0 {
		return result, nil
	}
	rows := transactionimport.ParseRows(sheet, mapping)

	brokers, err := loadImportBrokers(ctx, userID)
	if err != nil {
		return result, err
	}
	brokerIDs := resolveImportBrokers(rows, brokers, &result)

	assets, err := resolveImportAssets(ctx, rows)
	if err != nil {
		return result, err
	}
	for _, key := range sortedKeys(assets) {
		if assets[key].isNew && assets[key].err == "" {
			result.NewAssets = append(result.NewAssets, assets[key].input.Symbol)
		}
	}
	for i := range rows {
		if a, found := assets[assetKey(rows[i])]; found && a.err != "" && len(rows[i].Errors) == 0 {
			rows[i].Fail(transactionimport.FieldAssetSymbol, a.err)
		}
	}

	if err = flagImportDuplicates(ctx, userID, rows, brokerIDs); err != nil {
		return result, err
	}

	linked := map[uuid.UUID]bool{}
	for i := range rows {
		row := &rows[i]
		skip := len(row.Errors) > 0 || (row.Duplicate && skipDuplicates)
		if !skip && !dryRun {
			createImportedRow(ctx, userID, row, brokerIDs[i], assets, linked, brokers)
		}

		result.TotalRows++
		switch {
		case len(row.Errors) > 0:
			result.ErrorRows++
		case row.Duplicate && skipDuplicates:
			result.Duplicates++
		default:
			result.ValidRows++
		}
		if row.Duplicate && !skipDuplicates {
			result.Duplicates++
		}
		if row.Created {
			result.Created++
		}
	}
	sort.Strings(result.NewBrokers)
	result.Rows = rows
	return result, nil
}

// loadImportBrokers returns the enabled brokers of the catalog by lower-cased name, flagged when linked to the user
func loadImportBrokers(ctx context.Context, userID string) (map[string]*importBroker, error) {
	catalog, err := clients.C().Broker().ListBrokers(ctx, &brokerpb.ListBrokersRequest{EnabledOnly: true})
	if err != nil {
		return nil, err
	}
	linked, err := clients.C().Broker().ListUserBrokers(ctx, &brokerpb.ListUserBrokersRequest{UserId: userID})
	if err != nil {
		return nil, err
	}
	linkedIDs := map[string]bool{}
	for _, userBroker := range linked.GetUserBrokers() {
		linkedIDs[userBroker.GetBroker().GetId()] = true
	}

	brokers := map[string]*importBroker{}
	for _, b := range catalog.GetBrokers() {
		id, err := uuid.Parse(b.GetId())
		if err != nil {
			continue
		}
		brokers[strings.ToLower(strings.TrimSpace(b.GetName()))] = &importBroker{id: id, name: b.GetName(), linked: linkedIDs[b.GetId()]}
	}
	return brokers, nil
}

// resolveImportBrokers sets the broker of every valid row (returned by row index) and lists the brokers to link
func resolveImportBrokers(rows []transactionimport.Row, brokers map[string]*importBroker, result *ImportResult) map[int]uuid.UUID {
	ids := map[int]uuid.UUID{}
	toLink := map[string]bool{}
	for i := range rows {
		if len(rows[i].Errors) > 0 && rowHasField(rows[i], transactionimport.FieldBroker) {
			continue
		}
		broker, found := brokers[strings.ToLower(strings.TrimSpace(rows[i].BrokerName))]
		if !found {
			rows[i].Fail(transactionimport.FieldBroker, transactionimport.CodeBrokerUnknown)
			continue
		}
		ids[i] = broker.id
		rows[i].Input.BrokerID = broker.id
		if !broker.linked && !toLink[broker.name] {
			toLink[broker.name] = true
			result.NewBrokers = append(result.NewBrokers, broker.name)
		}
	}
	return ids
}

func rowHasField(row transactionimport.Row, field transactionimport.Field) bool {
	for _, e := range row.Errors {
		if e.Field == field {
			return true
		}
	}
	return false
}

// assetKey identifies the asset of a row (its ISIN, else its symbol)
func assetKey(row transactionimport.Row) string {
	if row.Asset.ISIN != "" {
		return "isin:" + strings.ToUpper(row.Asset.ISIN)
	}
	return "symbol:" + strings.ToLower(row.Asset.Symbol)
}

func sortedKeys(assets map[string]*importAsset) []string {
	keys := make([]string, 0, len(assets))
	for key := range assets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// resolveImportAssets finds the asset of every valid row (ISIN first, then symbol) or prepares its creation
func resolveImportAssets(ctx context.Context, rows []transactionimport.Row) (map[string]*importAsset, error) {
	assets := map[string]*importAsset{}
	for i := range rows {
		if len(rows[i].Errors) > 0 {
			continue
		}
		key := assetKey(rows[i])
		if _, done := assets[key]; done {
			continue
		}
		asset, err := findImportAsset(ctx, rows[i].Asset)
		if err != nil {
			return nil, err
		}
		assets[key] = asset
	}
	return assets, nil
}

func findImportAsset(ctx context.Context, ref transactionimport.AssetRef) (*importAsset, error) {
	search := ref.ISIN
	if search == "" {
		search = ref.Symbol
	}
	response, err := clients.C().Transaction().ListAssets(ctx, &transactionpb.ListAssetsRequest{
		Search: search, Page: 1, PageSize: models.MaxPageSize,
	})
	if err != nil {
		return nil, err
	}

	var bySymbol *models.Asset
	for _, protoAsset := range response.GetAssets() {
		asset := mappers.AssetFromProto(protoAsset)
		if ref.ISIN != "" {
			if asset.ISIN != nil && strings.EqualFold(*asset.ISIN, ref.ISIN) {
				return &importAsset{id: asset.ID}, nil
			}
			continue
		}
		if strings.EqualFold(asset.Symbol, ref.Symbol) && bySymbol == nil {
			a := asset
			bySymbol = &a
		}
	}
	if bySymbol != nil {
		return &importAsset{id: bySymbol.ID}, nil
	}

	// Unknown asset: it will be created
	input := models.AssetInput{Symbol: ref.Symbol, Name: ref.Name, Type: ref.Type}
	if input.Symbol == "" {
		input.Symbol = ref.ISIN
	}
	if input.Name == "" {
		input.Name = input.Symbol
	}
	if input.Type == "" {
		input.Type = models.AssetOther
	}
	if ref.ISIN != "" {
		isin := ref.ISIN
		input.ISIN = &isin
	}
	input.Normalize()
	asset := &importAsset{isNew: true, input: input}
	if _, err := input.IsValid(); err != nil {
		asset.err = transactionimport.CodeAssetUnknown
		if errors.Is(err, models.ErrAssetInvalid) {
			asset.err = err.Error()
		}
	}
	return asset, nil
}

// flagImportDuplicates marks the rows already imported: same external id for the broker in the database, or earlier in the file
func flagImportDuplicates(ctx context.Context, userID string, rows []transactionimport.Row, brokerIDs map[int]uuid.UUID) error {
	byBroker := map[uuid.UUID][]string{}
	externalIDs := map[int]string{}
	for i := range rows {
		brokerID, resolved := brokerIDs[i]
		if !resolved || len(rows[i].Errors) > 0 {
			continue
		}
		externalIDs[i] = transactionimport.ExternalIDFor(rows[i], brokerID)
		byBroker[brokerID] = append(byBroker[brokerID], externalIDs[i])
	}

	existing := map[uuid.UUID]map[string]bool{}
	for brokerID, ids := range byBroker {
		response, err := clients.C().Transaction().FindExistingExternalIds(ctx, &transactionpb.FindExistingExternalIdsRequest{
			UserId: userID, BrokerId: brokerID.String(), ExternalIds: ids,
		})
		if err != nil {
			return err
		}
		existing[brokerID] = map[string]bool{}
		for _, id := range response.GetExternalIds() {
			existing[brokerID][id] = true
		}
	}

	seen := map[string]bool{}
	for i := range rows {
		externalID, ok := externalIDs[i]
		if !ok {
			continue
		}
		key := brokerIDs[i].String() + "|" + externalID
		if existing[brokerIDs[i]][externalID] || seen[key] {
			rows[i].Duplicate = true
		}
		seen[key] = true
		rows[i].ExternalID = externalID
	}
	return nil
}

// createImportedRow links the broker, creates the asset and creates the transaction of a valid row
func createImportedRow(ctx context.Context, userID string, row *transactionimport.Row, brokerID uuid.UUID,
	assets map[string]*importAsset, linked map[uuid.UUID]bool, brokers map[string]*importBroker) {

	// Broker : linked to the user when needed
	broker := brokers[strings.ToLower(strings.TrimSpace(row.BrokerName))]
	if broker != nil && !broker.linked && !linked[brokerID] {
		if _, err := clients.C().Broker().CreateBrokerUser(ctx, &brokerpb.CreateBrokerUserRequest{UserId: userID, BrokerId: brokerID.String()}); err != nil {
			zap.L().Warn("Import: cannot link the broker", zap.Error(err))
			row.Fail(transactionimport.FieldBroker, transactionimport.CodeBrokerLinkFailed)
			return
		}
		linked[brokerID] = true
	}

	// Asset : created when unknown (once)
	asset := assets[assetKey(*row)]
	if asset.isNew {
		created, err := clients.C().Transaction().CreateAsset(ctx, &transactionpb.CreateAssetRequest{Input: mappers.AssetInputToProto(asset.input)})
		if err != nil {
			zap.L().Warn("Import: cannot create the asset", zap.Error(err))
			row.Fail(transactionimport.FieldAssetSymbol, transactionimport.CodeAssetCreate)
			return
		}
		asset.id, asset.isNew = mappers.AssetFromProto(created.GetAsset()).ID, false
	}

	// Transaction
	input := row.Input
	input.BrokerID, input.AssetID = brokerID, asset.id
	externalID := row.ExternalID
	input.ExternalID = &externalID
	input.Source = models.SourceCSV
	response, err := clients.C().Transaction().CreateTransaction(ctx, &transactionpb.CreateTransactionRequest{
		UserId: userID, Input: mappers.TransactionInputToProto(input),
	})
	if err != nil {
		if status.Code(err) == codes.Aborted {
			// Created in the meantime (or by a previous import): a duplicate, not an error
			row.Duplicate = true
			return
		}
		zap.L().Warn("Import: cannot create the transaction", zap.Int("line", row.Line), zap.Error(err))
		code := transactionimport.CodeCreateFailed
		if status.Code(err) == codes.InvalidArgument {
			code = status.Convert(err).Message()
		}
		row.Fail("", code)
		return
	}
	id, _ := uuid.Parse(response.GetTransaction().GetId())
	row.Created, row.TransactionID = true, &id
}

// GetTransactionImportTemplate godoc
//
//	@Id				GetTransactionImportTemplate
//
//	@Summary		Download the transaction import template
//	@Description	Returns an empty spreadsheet with every importable column (localized headers, one example row) to fill in and upload to the import endpoint.
//	@Tags			Transactions
//	@Produce		text/csv
//	@Produce		application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
//	@Security		Bearer
//	@Param			format	query		string	false	"csv (default) | xlsx"
//	@Param			lang	query		string	false	"language of the headers (en | fr), defaults from Accept-Language"
//	@Success		200		{file}		file					"template file"
//	@Failure		400		{object}	render.ErrorResponse	"Bad Request (format-invalid)"
//	@Failure		401		{string}	string					"Permission denied"
//	@Failure		500		{object}	render.ErrorResponse	"Internal Server Error"
//	@Router			/api/v1/transaction/import/template [get]
func GetTransactionImportTemplate(w http.ResponseWriter, r *http.Request) {
	if _, ok := U().GetUserIDFromContext(r); !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	format := r.URL.Query().Get("format")
	if format == "" {
		format = exportFormatCSV
	}
	contentType, ok := exportContentTypes[format]
	if !ok {
		render.BadRequest(w, r, models.ErrFormatInvalid)
		return
	}

	lang := i18n.Negotiate(r)
	importable := make(map[string]bool, len(transactionimport.Fields))
	for _, f := range transactionimport.Fields {
		importable[string(f)] = true
	}
	columns := spit.Columns{}
	for _, column := range transactionExportColumns(lang) {
		if importable[column.Name] {
			columns = append(columns, column)
		}
	}

	example := spit.Data{
		"date":         time.Now().UTC().AddDate(0, -1, 0).Format("2006-01-02"),
		"type":         string(models.BUY),
		"broker":       "Degiro",
		"asset_symbol": "AAPL",
		"asset_name":   i18n.T(lang, "import.example.asset_name", "Apple Inc.", nil),
		"asset_type":   string(models.AssetStock),
		"isin":         "US0378331005",
		"quantity":     "2",
		"price_unit":   "190",
		"price":        "380",
		"currency":     "USD",
		"fee":          "1",
		"fee_currency": "EUR",
		"notes":        i18n.T(lang, "import.example.notes", "First purchase", nil),
		"external_id":  "",
	}
	table := spit.NewTable(spit.DataSlice{example}, columns, true)
	params := spit.FileWriteParams{Filename: i18n.T(lang, "import.template.filename", "transactions_import_template", nil), UseTempFile: true}

	var (
		result *spit.FileWriteResult
		err    error
	)
	if format == exportFormatXLSX {
		result, err = spit.ExportXLSX(spit.NewSpreadsheetExcelize(i18n.T(lang, "export.sheet.transactions", "Transactions", nil), table), params)
	} else {
		result, err = spit.ExportCSV(csvSeparator(lang), table, params)
	}
	if err != nil {
		render.Error(w, r, err, "Import template")
		return
	}
	defer func() {
		if removeErr := os.Remove(result.Filepath); removeErr != nil {
			zap.L().Warn("Remove template file", zap.String("path", result.Filepath), zap.Error(removeErr))
		}
	}()

	content, err := os.ReadFile(result.Filepath)
	if err != nil {
		render.Error(w, r, err, "Import template")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+result.Filename+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(content); err != nil {
		zap.L().Warn("Write template", zap.Error(err))
	}
}

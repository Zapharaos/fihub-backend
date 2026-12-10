package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/go-spit"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/text/language"
)

const (
	exportFormatCSV  = "csv"
	exportFormatXLSX = "xlsx"
	exportFormatJSON = "json"
	// HeaderExportTruncated is set to "true" when the export was limited to models.MaxExportRows rows
	HeaderExportTruncated = "X-Export-Truncated"
	// exportPresetFull is the default preset (every column)
	exportPresetFull = "full"
)

var (
	errExportColumnsInvalid          = errors.New("export-columns-invalid")
	errExportPresetInvalid           = errors.New("export-preset-invalid")
	errExportDelimiterInvalid        = errors.New("export-delimiter-invalid")
	errExportDecimalSeparatorInvalid = errors.New("export-decimal-separator-invalid")
	errExportHeaderInvalid           = errors.New("export-header-invalid")
)

var exportContentTypes = map[string]string{
	exportFormatCSV:  "text/csv; charset=utf-8",
	exportFormatXLSX: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	exportFormatJSON: "application/json; charset=utf-8",
}

// transactionExportKeys are the keys of the exported columns, in order (their labels are translated: export.col.<key>).
var transactionExportKeys = []string{
	"date", "type", "broker", "account", "asset_symbol", "asset_name", "asset_type", "isin", "quantity", "price_unit", "price",
	"currency", "fee", "fee_currency", "source", "notes", "external_id",
}

// transactionExportExtraKeys are the columns only exported on request (columns parameter)
var transactionExportExtraKeys = []string{"id", "account_id", "asset_id", "import_filename", "sync_run_id"}

// transactionExportPresets are the column presets offered by the export dialog
var transactionExportPresets = map[string][]string{
	exportPresetFull: transactionExportKeys,
	"compact":        {"date", "type", "account", "asset_symbol", "quantity", "price_unit", "price", "currency", "fee"},
	"tax":            {"date", "type", "account", "asset_symbol", "asset_name", "isin", "quantity", "price_unit", "price", "fee", "currency"},
}

// exportDecimalKeys are the decimal columns (numeric cells in XLSX, decimal separator applied in CSV)
var exportDecimalKeys = map[string]bool{"quantity": true, "price_unit": true, "price": true, "fee": true}

// exportOptions are the options of an export
type exportOptions struct {
	Format string
	// Columns are the exported keys, in order
	Columns []string
	// Delimiter of the CSV fields (one character)
	Delimiter string
	// DecimalSeparator of the CSV decimals ("." or ",")
	DecimalSeparator string
	Header           bool
	Lang             language.Tag
}

// parseExportOptions parses the format, columns / preset, delimiter, decimal_separator and header parameters.
// The defaults keep the historical export: every column, header, "." decimals, delimiter of the language.
func parseExportOptions(r *http.Request) (exportOptions, error) {
	query := r.URL.Query()
	options := exportOptions{Format: strings.ToLower(query.Get("format")), Header: true, DecimalSeparator: ".", Lang: i18n.Negotiate(r)}
	if _, ok := exportContentTypes[options.Format]; !ok {
		return options, models.ErrFormatInvalid
	}

	preset := strings.ToLower(query.Get("preset"))
	if preset == "" {
		preset = exportPresetFull
	}
	columns, ok := transactionExportPresets[preset]
	if !ok {
		return options, errExportPresetInvalid
	}
	if requested := splitList(query["columns"]); len(requested) > 0 {
		allowed := map[string]bool{}
		for _, key := range append(append([]string{}, transactionExportKeys...), transactionExportExtraKeys...) {
			allowed[key] = true
		}
		seen := map[string]bool{}
		columns = nil
		for _, key := range requested {
			key = strings.ToLower(key)
			if !allowed[key] || seen[key] {
				return options, errExportColumnsInvalid
			}
			seen[key] = true
			columns = append(columns, key)
		}
	}
	options.Columns = columns

	switch delimiter := query.Get("delimiter"); delimiter {
	case "":
		options.Delimiter = csvSeparator(options.Lang)
	case ",", "comma":
		options.Delimiter = ","
	case ";", "semicolon":
		options.Delimiter = ";"
	case "|", "pipe":
		options.Delimiter = "|"
	case "tab", "\t":
		options.Delimiter = "\t"
	default:
		return options, errExportDelimiterInvalid
	}
	switch separator := query.Get("decimal_separator"); separator {
	case "", ".", "dot":
	case ",", "comma":
		options.DecimalSeparator = ","
	default:
		return options, errExportDecimalSeparatorInvalid
	}
	if header := query.Get("header"); header != "" {
		value, err := strconv.ParseBool(header)
		if err != nil {
			return options, errExportHeaderInvalid
		}
		options.Header = value
	}
	return options, nil
}

// transactionExportColumns builds the exported columns with their labels in a language
func transactionExportColumns(keys []string, lang language.Tag) spit.Columns {
	columns := make(spit.Columns, len(keys))
	for i, key := range keys {
		columns[i] = spit.NewColumn(key, i18n.T(lang, "export.col."+key, key, nil))
	}
	return columns
}

// ExportTransactions godoc
//
// @Id 				ExportTransactions
//
// @Summary 		Export transactions
// @Description 	Exports the user's transactions (same filters as the list, max 50 000 rows) as a CSV, XLSX or JSON file.
// @Description 	When more rows match, the export is truncated and the X-Export-Truncated header is set to true.
// @Description 	Columns: date, type, broker, account, asset_symbol, asset_name, asset_type, isin, quantity, price_unit,
// @Description 	price, currency, fee, fee_currency, source, notes, external_id (preset full, the default) and, on request
// @Description 	only, id, account_id, asset_id, import_filename, sync_run_id. Presets: full, compact (date, type, account,
// @Description 	asset_symbol, quantity, price_unit, price, currency, fee), tax (date, type, account, asset_symbol,
// @Description 	asset_name, isin, quantity, price_unit, price, fee, currency). JSON: an array of objects keyed by column
// @Description 	(decimals as strings, the header and CSV options are ignored). French Excel: delimiter=semicolon and decimal_separator=comma
// @Tags 			Transactions
// @Produce 		text/csv
// @Produce 		application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Produce 		json
// @Param 			format 		query 	string 		true 	"csv | xlsx | json" Enums(csv, xlsx, json)
// @Param 			preset 		query 	string 		false 	"columns preset: full (default) | compact | tax" Enums(full, compact, tax)
// @Param 			columns 	query 	[]string 	false 	"exported columns, in order (repeatable or comma separated; overrides preset)" collectionFormat(multi)
// @Param 			delimiter 	query 	string 		false 	"CSV delimiter: comma | semicolon | tab | pipe (or the URL-encoded character, e.g. %3B; default: semicolon in French, comma otherwise)"
// @Param 			decimal_separator query string false 	"CSV decimal separator: dot (default) | comma (or the URL-encoded character)"
// @Param 			header 		query 	bool 		false 	"write the header row (default true)"
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			asset_id 	query 	[]string 	false 	"asset ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			type 		query 	[]string 	false 	"transaction types (repeatable or comma separated)" collectionFormat(multi)
// @Param 			source 		query 	[]string 	false 	"sources: manual | csv | api (repeatable or comma separated)" collectionFormat(multi)
// @Param 			currency 	query 	[]string 	false 	"currencies (repeatable or comma separated)" collectionFormat(multi)
// @Param 			min_amount 	query 	string 		false 	"min amount (price, decimal, inclusive)"
// @Param 			max_amount 	query 	string 		false 	"max amount (price, decimal, inclusive)"
// @Param 			min_quantity 	query 	string 		false 	"min quantity (decimal, inclusive)"
// @Param 			max_quantity 	query 	string 		false 	"max quantity (decimal, inclusive)"
// @Param 			sync_run_id query 	string 		false 	"only the transactions created by this synchronization run"
// @Param 			import_id 	query 	string 		false 	"only the transactions created by this file import"
// @Param 			from 		query 	string 		false 	"min date (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"max date (RFC3339, inclusive)"
// @Param 			search 		query 	string 		false 	"search on asset symbol/name/isin, notes and external id"
// @Param 			lang 		query 	string 		false 	"language of the headers (en | fr), defaults from Accept-Language"
// @Param 			sort 		query 	string 		false 	"date | -date (default) | price | -price | quantity | -quantity | asset | -asset"
// @Security 		Bearer
// @Success 		200 {file} 		file 						"transactions-YYYYMMDD.csv|xlsx|json"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (format-invalid, export-preset-invalid, export-columns-invalid, export-delimiter-invalid, export-decimal-separator-invalid, export-header-invalid, sort-invalid, type-invalid, date-invalid, currency-invalid, source-invalid, amount-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/transaction/export [get]
func ExportTransactions(w http.ResponseWriter, r *http.Request) {

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	options, err := parseExportOptions(r)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}

	// Parse the filters (pagination is ignored: the first MaxExportRows rows are exported)
	request, err := parseTransactionsQuery(r, userID)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	request.Page = 1
	request.PageSize = models.MaxExportRows

	response, err := clients.C().Transaction().ListTransactions(r.Context(), request)
	if err != nil {
		zap.L().Error("List transactions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	transactions, ok := withBrokers(w, r, response.GetTransactions())
	if !ok {
		return
	}

	content, err := buildTransactionsExport(transactions, options)
	if err != nil {
		render.Error(w, r, err, "Export transactions")
		return
	}

	filename := i18n.T(options.Lang, "export.filename", "transactions", nil) + "-" + time.Now().UTC().Format("20060102") + "." + options.Format
	w.Header().Set("Content-Type", exportContentTypes[options.Format])
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	if response.GetTotal() > int64(len(transactions)) {
		w.Header().Set(HeaderExportTruncated, "true")
	}
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(content); err != nil {
		zap.L().Warn("Write export", zap.Error(err))
	}
}

// uuidOrEmpty returns an optional uuid as a string
func uuidOrEmpty(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// exportRow returns the text values of a transaction by column key (decimals with a "." separator)
func exportRow(t models.Transaction) map[string]string {
	return map[string]string{
		"id":              t.ID.String(),
		"date":            t.Date.UTC().Format(time.RFC3339),
		"type":            string(t.Type),
		"broker":          t.Broker.Name,
		"account":         t.Account.Name,
		"account_id":      t.AccountID.String(),
		"asset_id":        t.AssetID.String(),
		"asset_symbol":    t.Asset.Symbol,
		"asset_name":      t.Asset.Name,
		"asset_type":      string(t.Asset.Type),
		"isin":            stringOrEmpty(t.Asset.ISIN),
		"quantity":        t.Quantity.String(),
		"price_unit":      t.PriceUnit.String(),
		"price":           t.Price.String(),
		"currency":        t.Currency,
		"fee":             t.Fee.String(),
		"fee_currency":    t.FeeCurrency,
		"source":          string(t.Source),
		"notes":           stringOrEmpty(t.Notes),
		"external_id":     stringOrEmpty(t.ExternalID),
		"import_filename": stringOrEmpty(t.ImportFilename),
		"sync_run_id":     uuidOrEmpty(t.SyncRunID),
	}
}

// buildTransactionsExport generates the export file and returns its content
func buildTransactionsExport(transactions []models.Transaction, options exportOptions) ([]byte, error) {
	if options.Format == exportFormatJSON {
		rows := make([]map[string]string, len(transactions))
		for i, t := range transactions {
			values := exportRow(t)
			row := make(map[string]string, len(options.Columns))
			for _, key := range options.Columns {
				row[key] = values[key]
			}
			rows[i] = row
		}
		return json.Marshal(rows)
	}

	data := make(spit.DataSlice, len(transactions))
	for i, t := range transactions {
		values := exportRow(t)
		row := spit.Data{}
		for _, key := range options.Columns {
			value := values[key]
			switch {
			case exportDecimalKeys[key] && options.Format == exportFormatXLSX:
				// XLSX uses numeric cells
				number, _ := strconv.ParseFloat(value, 64)
				row[key] = number
			case exportDecimalKeys[key]:
				// CSV keeps the exact decimal representation
				row[key] = strings.Replace(value, ".", options.DecimalSeparator, 1)
			case options.Format == exportFormatCSV:
				// text cells written by users are neutralized in CSV (formula injection), XLSX stores them as strings
				row[key] = neutralizeCSVFormula(value)
			default:
				row[key] = value
			}
		}
		data[i] = row
	}

	table := spit.NewTable(data, transactionExportColumns(options.Columns, options.Lang), options.Header)
	params := spit.FileWriteParams{Filename: "transactions", UseTempFile: true}
	sheetName := i18n.T(options.Lang, "export.sheet.transactions", "Transactions", nil)

	var (
		result *spit.FileWriteResult
		err    error
	)
	if options.Format == exportFormatXLSX {
		result, err = spit.ExportXLSX(spit.NewSpreadsheetExcelize(sheetName, table), params)
	} else {
		result, err = spit.ExportCSV(options.Delimiter, table, params)
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if removeErr := os.Remove(result.Filepath); removeErr != nil {
			zap.L().Warn("Remove export file", zap.String("path", result.Filepath), zap.Error(removeErr))
		}
	}()

	return os.ReadFile(result.Filepath)
}

// csvSeparator returns the separator of the CSV files of a language (French spreadsheets expect a semicolon).
// The import accepts both.
func csvSeparator(lang language.Tag) string {
	if lang == language.French {
		return ";"
	}
	return ","
}

// neutralizeCSVFormula prefixes with a quote the values a spreadsheet would interpret as a formula
// (=, +, -, @, tab and carriage return), go-spit writes CSV values as is
func neutralizeCSVFormula(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func stringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

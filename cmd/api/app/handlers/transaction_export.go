package handlers

import (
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
	"go.uber.org/zap"
	"golang.org/x/text/language"
)

const (
	exportFormatCSV  = "csv"
	exportFormatXLSX = "xlsx"
	// HeaderExportTruncated is set to "true" when the export was limited to models.MaxExportRows rows
	HeaderExportTruncated = "X-Export-Truncated"
)

var exportContentTypes = map[string]string{
	exportFormatCSV:  "text/csv; charset=utf-8",
	exportFormatXLSX: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

// transactionExportKeys are the keys of the exported columns, in order (their labels are translated: export.col.<key>).
var transactionExportKeys = []string{
	"date", "type", "broker", "account", "asset_symbol", "asset_name", "asset_type", "isin", "quantity", "price_unit", "price",
	"currency", "fee", "fee_currency", "source", "notes", "external_id",
}

// transactionExportColumns builds the exported columns with their labels in a language
func transactionExportColumns(lang language.Tag) spit.Columns {
	columns := make(spit.Columns, len(transactionExportKeys))
	for i, key := range transactionExportKeys {
		columns[i] = spit.NewColumn(key, i18n.T(lang, "export.col."+key, key, nil))
	}
	return columns
}

// ExportTransactions godoc
//
// @Id 				ExportTransactions
//
// @Summary 		Export transactions
// @Description 	Exports the user's transactions (same filters as the list, max 50 000 rows) as a CSV or XLSX file.
// @Description 	When more rows match, the export is truncated and the X-Export-Truncated header is set to true.
// @Tags 			Transactions
// @Produce 		text/csv
// @Produce 		application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Param 			format 		query 	string 		true 	"csv | xlsx"
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable)" collectionFormat(multi)
// @Param 			asset_id 	query 	[]string 	false 	"asset ids (repeatable)" collectionFormat(multi)
// @Param 			type 		query 	[]string 	false 	"transaction types (repeatable)" collectionFormat(multi)
// @Param 			currency 	query 	string 		false 	"currency"
// @Param 			from 		query 	string 		false 	"min date (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"max date (RFC3339, inclusive)"
// @Param 			search 		query 	string 		false 	"search on asset symbol/name and notes"
// @Param 			lang 		query 	string 		false 	"language of the headers (en | fr), defaults from Accept-Language"
// @Param 			sort 		query 	string 		false 	"date | -date (default) | price | -price | quantity | -quantity | asset | -asset"
// @Security 		Bearer
// @Success 		200 {file} 		file 						"transactions-YYYYMMDD.csv|xlsx"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (format-invalid, sort-invalid, type-invalid, date-invalid, currency-invalid)"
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

	format := r.URL.Query().Get("format")
	contentType, ok := exportContentTypes[format]
	if !ok {
		render.BadRequest(w, r, models.ErrFormatInvalid)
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

	lang := i18n.Negotiate(r)
	content, err := buildTransactionsExport(transactions, format, lang)
	if err != nil {
		render.Error(w, r, err, "Export transactions")
		return
	}

	filename := i18n.T(lang, "export.filename", "transactions", nil) + "-" + time.Now().UTC().Format("20060102") + "." + format
	w.Header().Set("Content-Type", contentType)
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

// buildTransactionsExport generates the export file with go-spit and returns its content
func buildTransactionsExport(transactions []models.Transaction, format string, lang language.Tag) ([]byte, error) {
	data := make(spit.DataSlice, len(transactions))
	for i, t := range transactions {
		// text cells written by users are neutralized in CSV (formula injection), XLSX stores them as strings
		text := func(s string) string {
			if format == exportFormatCSV {
				return neutralizeCSVFormula(s)
			}
			return s
		}
		row := spit.Data{
			"date":         t.Date.UTC().Format(time.RFC3339),
			"type":         string(t.Type),
			"broker":       text(t.Broker.Name),
			"account":      text(t.Account.Name),
			"asset_symbol": text(t.Asset.Symbol),
			"asset_name":   text(t.Asset.Name),
			"asset_type":   string(t.Asset.Type),
			"isin":         text(stringOrEmpty(t.Asset.ISIN)),
			"currency":     text(t.Currency),
			"fee_currency": text(t.FeeCurrency),
			"source":       string(t.Source),
			"notes":        text(stringOrEmpty(t.Notes)),
			"external_id":  text(stringOrEmpty(t.ExternalID)),
		}
		// CSV keeps the exact decimal representation, XLSX uses numeric cells
		if format == exportFormatXLSX {
			row["quantity"] = t.Quantity.InexactFloat64()
			row["price_unit"] = t.PriceUnit.InexactFloat64()
			row["price"] = t.Price.InexactFloat64()
			row["fee"] = t.Fee.InexactFloat64()
		} else {
			row["quantity"] = t.Quantity.String()
			row["price_unit"] = t.PriceUnit.String()
			row["price"] = t.Price.String()
			row["fee"] = t.Fee.String()
		}
		data[i] = row
	}

	table := spit.NewTable(data, transactionExportColumns(lang), true)
	params := spit.FileWriteParams{Filename: "transactions", UseTempFile: true}
	sheetName := i18n.T(lang, "export.sheet.transactions", "Transactions", nil)

	var (
		result *spit.FileWriteResult
		err    error
	)
	if format == exportFormatXLSX {
		result, err = spit.ExportXLSX(spit.NewSpreadsheetExcelize(sheetName, table), params)
	} else {
		result, err = spit.ExportCSV(csvSeparator(lang), table, params)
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
	if s != "" && strings.ContainsRune("=+-@	", rune(s[0])) {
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

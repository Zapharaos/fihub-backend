// Package importer reads CSV / XLSX files of transactions and converts their rows to normalized
// transactions through presets (known export formats) or a manual mapping (generic preset).
package importer

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/charmap"
)

// File formats
const (
	FormatCSV  = "csv"
	FormatXLSX = "xlsx"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Table is the content of an imported file: the header and the data rows with their line numbers
// (line 1 is the header)
type Table struct {
	Format  string
	Headers []string
	Rows    [][]string
	Lines   []int
}

// DetectFormat returns the format of a file from its content (zip signature) and its extension
func DetectFormat(filename string, data []byte) string {
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) || strings.EqualFold(filepath.Ext(filename), ".xlsx") {
		return FormatXLSX
	}
	return FormatCSV
}

// ReadTable reads a CSV or XLSX file. Empty rows are skipped (line numbers are preserved).
// It fails with models.ErrImportFileTooLarge, models.ErrImportTooManyRows or models.ErrImportFileInvalid.
func ReadTable(filename string, data []byte) (Table, error) {
	if len(data) > models.ImportMaxFileSize {
		return Table{}, models.ErrImportFileTooLarge
	}
	format := DetectFormat(filename, data)

	var (
		records [][]string
		lines   []int
		err     error
	)
	if format == FormatXLSX {
		records, err = readXLSX(data)
		lines = make([]int, len(records))
		for i := range lines {
			lines[i] = i + 1
		}
	} else {
		records, lines, err = readCSV(data)
	}
	if err != nil {
		return Table{}, err
	}

	table := Table{Format: format}
	headerFound := false
	for i, record := range records {
		if isEmptyRecord(record) {
			continue
		}
		if !headerFound {
			table.Headers = make([]string, len(record))
			for j, h := range record {
				table.Headers[j] = strings.TrimSpace(h)
			}
			headerFound = true
			continue
		}
		if len(table.Rows) >= models.ImportMaxRows {
			return Table{}, models.ErrImportTooManyRows
		}
		table.Rows = append(table.Rows, record)
		table.Lines = append(table.Lines, lines[i])
	}
	if !headerFound {
		return Table{}, models.ErrImportFileInvalid
	}
	return table, nil
}

func isEmptyRecord(record []string) bool {
	for _, v := range record {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

// decodeText removes a UTF-8 BOM, and converts Windows-1252 content (invalid UTF-8) to UTF-8
func decodeText(data []byte) ([]byte, error) {
	data = bytes.TrimPrefix(data, utf8BOM)
	if utf8.Valid(data) {
		return data, nil
	}
	return charmap.Windows1252.NewDecoder().Bytes(data)
}

// detectSeparator returns the most frequent separator among , ; and tab in the first line (outside quotes)
func detectSeparator(data []byte) rune {
	counts := map[rune]int{}
	inQuotes := false
	for _, r := range string(data) {
		if r == '"' {
			inQuotes = !inQuotes
			continue
		}
		if !inQuotes && (r == '\n' || r == '\r') {
			break
		}
		if !inQuotes && (r == ',' || r == ';' || r == '\t') {
			counts[r]++
		}
	}
	best, bestCount := ',', 0
	for _, r := range []rune{',', ';', '\t'} {
		if counts[r] > bestCount {
			best, bestCount = r, counts[r]
		}
	}
	return best
}

// readCSV returns the records and their line numbers in the file (empty lines are skipped by encoding/csv)
func readCSV(data []byte) ([][]string, []int, error) {
	text, err := decodeText(data)
	if err != nil {
		return nil, nil, models.ErrImportFileInvalid
	}
	if bytes.IndexByte(text, 0) >= 0 {
		// binary content (or UTF-16, unsupported)
		return nil, nil, models.ErrImportFileInvalid
	}

	reader := csv.NewReader(bytes.NewReader(text))
	reader.Comma = detectSeparator(text)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.ReuseRecord = false

	var (
		records [][]string
		lines   []int
	)
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, models.ErrImportFileInvalid
		}
		if len(records) > models.ImportMaxRows+1 {
			return nil, nil, models.ErrImportTooManyRows
		}
		line, _ := reader.FieldPos(0)
		records = append(records, record)
		lines = append(lines, line)
	}
	return records, lines, nil
}

// xlsxOptions limit the decompressed size (zip bomb protection). Cell values are read as stored:
// formulas are never evaluated (excelize returns the cached value).
var xlsxOptions = excelize.Options{
	UnzipSizeLimit:    200 << 20,
	UnzipXMLSizeLimit: 50 << 20,
}

func readXLSX(data []byte) (records [][]string, err error) {
	f, err := excelize.OpenReader(bytes.NewReader(data), xlsxOptions)
	if err != nil {
		return nil, models.ErrImportFileInvalid
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = models.ErrImportFileInvalid
		}
	}()

	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, models.ErrImportFileInvalid
	}
	// GetRows keeps the empty rows between data rows, so that line numbers match the spreadsheet
	records, err = f.GetRows(sheets[0])
	if err != nil {
		return nil, models.ErrImportFileInvalid
	}
	if len(records) > models.ImportMaxRows+1 {
		return nil, models.ErrImportTooManyRows
	}
	return records, nil
}

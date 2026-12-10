package analysis

import (
	"strings"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
)

// Symbols of the seeded benchmark indices (migration 20261220100000_analysis.sql)
const (
	BenchmarkCAC40     = "^FCHI"
	BenchmarkSP500     = "^GSPC"
	BenchmarkMSCIWorld = "URTH"
	BenchmarkEuroStoxx = "^STOXX50E"
	BenchmarkStoxx600  = "^STOXX"
	BenchmarkEmerging  = "EEM"
	BenchmarkNasdaq100 = "^NDX"
	BenchmarkBitcoin   = "BTC"
)

// euroArea are the countries benchmarked against the Euro Stoxx 50 (France has the CAC 40)
var euroArea = map[string]bool{"DE": true, "NL": true, "IT": true, "ES": true, "BE": true, "AT": true, "FI": true,
	"IE": true, "PT": true, "LU": true, "GR": true}

// fundKeywords map the words of the name / symbol of a fund or ETF to an index, the first match wins (most
// specific first). Words are matched on the upper-cased text where every non alphanumeric character is a space.
var fundKeywords = []struct {
	words  []string
	symbol string
}{
	{[]string{"S P 500", "SP500", "SP 500", "S P500"}, BenchmarkSP500},
	{[]string{"NASDAQ"}, BenchmarkNasdaq100},
	{[]string{"EURO STOXX 50", "EUROSTOXX 50", "EUROSTOXX50", "STOXX 50"}, BenchmarkEuroStoxx},
	{[]string{"EMERGING", "EMERGENTE", "EMERGENTS", "EM", "ASIA", "ASIE"}, BenchmarkEmerging},
	{[]string{"STOXX EUROPE 600", "STOXX 600", "EUROPE"}, BenchmarkStoxx600},
	{[]string{"CAC"}, BenchmarkCAC40},
	{[]string{"WORLD", "ACWI"}, BenchmarkMSCIWorld},
}

func normalize(s string) string {
	b := []byte(strings.ToUpper(s))
	for i, c := range b {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = ' '
		}
	}
	return " " + strings.Join(strings.Fields(string(b)), " ") + " "
}

// FundBenchmarkSymbol infers the index of a fund or ETF from its name and symbol ("" when nothing matches)
func FundBenchmarkSymbol(name, symbol string) string {
	text := normalize(name) + normalize(symbol)
	for _, k := range fundKeywords {
		for _, w := range k.words {
			if strings.Contains(text, " "+w+" ") {
				return k.symbol
			}
		}
	}
	return ""
}

// DefaultBenchmarkSymbol returns the symbol of the default benchmark of an asset ("" for cash: none):
// crypto → Bitcoin; funds / ETFs → inferred from their name (else MSCI World); stocks → by country.
func DefaultBenchmarkSymbol(a portfolio.Asset) string {
	switch {
	case a.Type == models.AssetCash:
		return ""
	case a.Type == models.AssetCrypto:
		return BenchmarkBitcoin
	case a.Type != models.AssetStock:
		if s := FundBenchmarkSymbol(a.Name, a.Symbol); s != "" {
			return s
		}
		return BenchmarkMSCIWorld
	case a.Country == "FR":
		return BenchmarkCAC40
	case a.Country == "US":
		return BenchmarkSP500
	case euroArea[a.Country]:
		return BenchmarkEuroStoxx
	}
	return BenchmarkMSCIWorld
}

package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNeutralizeCSVFormula(t *testing.T) {
	for in, expected := range map[string]string{
		"=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")",
		"+1":                "'+1",
		"-2+3":              "'-2+3",
		"@SUM(A1)":          "'@SUM(A1)",
		"\tcmd":             "'\tcmd",
		"Apple":             "Apple",
		"":                  "",
	} {
		assert.Equal(t, expected, neutralizeCSVFormula(in), in)
	}
}

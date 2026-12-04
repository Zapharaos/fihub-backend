package templates

import (
	"github.com/Zapharaos/go-at"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest"
	"testing"
)

func TestTemplate_Build(t *testing.T) {
	logger := zaptest.NewLogger(t)
	zap.ReplaceGlobals(logger)

	t.Run("content template render", func(t *testing.T) {
		tmpl := goat.Template{
			Name:       "test_template",
			ContentRaw: "{{.Name",
			Data:       nil,
		}

		labels := LayoutLabels{
			Help:       "Help",
			Copyrights: "Copyrights",
		}

		result, err := Build(tmpl, labels)
		assert.Error(t, err)
		assert.Equal(t, "", result)
	})

	t.Run("successful build", func(t *testing.T) {
		tmpl := goat.Template{
			Name:       "test_template",
			ContentRaw: "{{.Content}}",
			Data:       map[string]string{"Content": "Hello World"},
		}

		labels := LayoutLabels{
			Help:       "Help",
			Copyrights: "Copyrights",
		}

		result, err := Build(tmpl, labels)
		assert.NoError(t, err)
		assert.Contains(t, result, "Hello World")
		assert.Contains(t, result, "Help")
		assert.Contains(t, result, "Copyrights")
	})
}

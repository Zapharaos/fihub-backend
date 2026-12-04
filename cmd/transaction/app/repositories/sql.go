package repositories

import (
	"errors"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
)

// isPgError reports whether err is a postgres error with the given SQLSTATE code
func isPgError(err error, code string) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return string(pqErr.Code) == code
	}
	return false
}

// queryArgs accumulates positional query arguments and returns their placeholders
type queryArgs struct {
	values []interface{}
}

// add appends a value and returns its positional placeholder ($n)
func (q *queryArgs) add(v interface{}) string {
	q.values = append(q.values, v)
	return "$" + strconv.Itoa(len(q.values))
}

// likePattern escapes LIKE wildcards and wraps the value with % for a "contains" search
func likePattern(s string) string {
	r := strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// Package httpinput decodes bounded, explicit form contracts without retaining bodies.
package httpinput

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"unicode/utf8"

	"github.com/black-sight/lure/internal/fault"
)

func Form(w http.ResponseWriter, r *http.Request, fields ...string) (url.Values, error) {
	return FormLimit(w, r, 16<<10, fields...)
}

func FormLimit(w http.ResponseWriter, r *http.Request, limit int64, fields ...string) (url.Values, error) {
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || (params["charset"] != "" && params["charset"] != "UTF-8" && params["charset"] != "utf-8") || r.URL.RawQuery != "" {
		return nil, fault.Invalid
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil || !utf8.Valid(b) {
		return nil, fault.Invalid
	}
	form, err := url.ParseQuery(string(b))
	if err != nil {
		return nil, fault.Invalid
	}
	for key, values := range form {
		if !slices.Contains(fields, key) || len(values) != 1 || !utf8.ValidString(values[0]) {
			return nil, fault.Invalid
		}
	}
	return form, nil
}

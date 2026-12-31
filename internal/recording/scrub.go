package recording

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"
)

// A value that is not listed here is replaced: what is new to the scrubber is private.
var (
	harmlessText    = []string{"", "Upgrade", "$http_upgrade", "Connection", "$connection_upgrade", "system", "root", "default"}
	harmlessNumbers = []string{"5000", "5001"} // DSM's own ports
	fieldName       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

const (
	largestHarmless = 1024 // switches, protocols, timeouts and the well-known ports
	firstNumber     = 20001
	dateLayout      = "Jan _2 15:04:05 2006 MST"
)

type scrubber struct{ text, number map[string]string }

// Scrub replaces every private value of a JSON answer and keeps its field names and types. One value always
// gets the same replacement.
func Scrub(raw []byte) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, errors.New("the answer is not JSON") // the cause may quote a value
	}
	s := scrubber{text: map[string]string{}, number: map[string]string{}}
	var clean bytes.Buffer
	e := json.NewEncoder(&clean)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(s.value("value", v)); err != nil {
		return nil, err
	}
	return clean.Bytes(), nil
}

func (s scrubber) value(field string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		clean := make(map[string]any, len(v))
		for _, name := range slices.Sorted(maps.Keys(v)) {
			cleanName := name
			if !fieldName.MatchString(name) { // data used as a name, such as a UUID
				cleanName = s.replace("key", name)
			}
			clean[cleanName] = s.value(cleanName, v[name])
		}
		return clean
	case []any:
		clean := make([]any, len(v))
		for i := range v {
			clean[i] = s.value(field, v[i])
		}
		return clean
	case string:
		if slices.Contains(harmlessText, v) {
			return v
		}
		if _, err := time.Parse(dateLayout, v); err == nil {
			return map[bool]string{true: "May  6 00:00:00 2034 GMT", false: "May  6 00:00:00 2024 GMT"}[field == "valid_till"]
		}
		return s.replace(field, v)
	case json.Number:
		if n, err := v.Int64(); slices.Contains(harmlessNumbers, v.String()) || err == nil && n >= -1 && n <= largestHarmless {
			return v
		}
		if s.number[v.String()] == "" {
			s.number[v.String()] = fmt.Sprint(firstNumber + len(s.number))
		}
		return json.Number(s.number[v.String()])
	default: // true, false, null
		return v
	}
}

func (s scrubber) replace(field, v string) string {
	if s.text[v] == "" {
		s.text[v] = fmt.Sprintf("%s-%d", field, len(s.text)+1)
	}
	return s.text[v]
}

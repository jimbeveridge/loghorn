package duckstore

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jimbeveridge/loghorn/internal/record"
	"github.com/jimbeveridge/loghorn/internal/schema"
)

// standardField is the field whose value column c holds.
func standardField(c record.StandardColumn) schema.Field {
	if c.Int {
		return schema.Field{Path: c.Name, Type: schema.TInt}
	}
	return schema.Field{Path: c.Name, Type: schema.TString}
}

// standardValue is what column c of r stores: schema.Convert's int64 or
// string, or nil for a value that is missing, empty or doesn't fit. It is
// what relation's JSON read (jsonConv) gives for a field of the column's
// type, so storedRead can read the column in its place. For a resource
// column it is record.Identity's string.
func standardValue(r record.Record, c record.StandardColumn) any {
	var x any
	if c.Resource {
		x = record.Identity(r.Fields, c.Name)
	} else {
		x = r.Fields[c.Name]
	}
	if x == nil {
		return nil
	}
	if !c.Int {
		switch x.(type) {
		case string, bool:
		default:
			// Convert writes a number as it was sent, and an array with
			// HTML escapes; the JSON read gives neither.
			x = jsonReadText(x)
		}
	}
	v := schema.Convert(x, standardField(c))
	switch {
	case v.Bad || v.Empty:
		return nil
	case c.Int:
		return v.Int
	case !utf8.ValidString(v.Str):
		// DuckDB refuses the whole row for such text. As the JSON encoder
		// does, each bad byte becomes a U+FFFD.
		return string([]rune(v.Str))
	}
	return v.Str
}

// jsonReadText is the text DuckDB gives for x, a value of attributes that is
// neither a string nor a bool: attributes' own encoding, but for the numbers
// and escapes DuckDB writes in its own way when it extracts a value.
func jsonReadText(x any) string {
	if n, ok := x.(json.Number); ok && !json.Valid([]byte(n)) {
		return string(n) // attributes holds it as a string
	}
	s := encodeJSON(readNumbers(x))
	if !strings.Contains(s, `\u`) {
		return s
	}
	// The encoder escapes control characters in lower-case hex, and also
	// U+2028, U+2029 and the U+FFFD of a bad byte. DuckDB escapes only the
	// control characters, in upper case.
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if s[i+1] != 'u' {
			b.WriteString(s[i : i+2])
			i++
			continue
		}
		hex := s[i+2 : i+6]
		if r, _ := strconv.ParseUint(hex, 16, 32); r < 0x20 {
			b.WriteString(`\u` + strings.ToUpper(hex))
		} else {
			b.WriteRune(rune(r))
		}
		i += 5
	}
	return b.String()
}

// readNumbers is x with every number as DuckDB writes it.
func readNumbers(x any) any {
	switch x := x.(type) {
	case json.Number:
		return json.Number(readNumber(string(x)))
	case []any:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = readNumbers(y)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, y := range x {
			out[k] = readNumbers(y)
		}
		return out
	}
	return x
}

// readNumber is JSON number n as DuckDB writes it: an integer as it is, but
// for -0; any other as the shortest text of its double (1.50 is 1.5, 1e5 is
// 100000.0), and one past a double's range as it is. Text that is no JSON
// number is left alone.
func readNumber(n string) string {
	if n == "-0" {
		return "0"
	}
	if !strings.ContainsAny(n, ".eE") || !json.Valid([]byte(n)) {
		return n
	}
	f, err := strconv.ParseFloat(n, 64)
	if err != nil {
		return n
	}
	if a := math.Abs(f); a != 0 && (a < 1e-6 || a >= 1e21) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		mant, exp, _ := strings.Cut(s, "e")
		sign := ""
		if exp[0] == '-' {
			sign = "-"
		}
		return mant + "e" + sign + strings.TrimLeft(exp[1:], "0")
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

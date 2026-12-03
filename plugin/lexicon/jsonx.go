package lexicon

import (
	"encoding/json"
	"strconv"
	"strings"
)

func jsonParse(s string) (any, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, false
	}
	return v, true
}

func jsonToStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func jsonValueOf(s string) any {
	if v, ok := jsonParse(s); ok {
		return v
	}
	return s
}

func parsePathBrackets(path string) []string {
	var out []string
	for {
		i := strings.IndexByte(path, '[')
		if i < 0 {
			break
		}
		j := strings.IndexByte(path[i:], ']')
		if j < 0 {
			break
		}
		seg := strings.TrimSpace(path[i+1 : i+j])
		seg = strings.Trim(seg, `"'`)
		out = append(out, seg)
		path = path[i+j+1:]
	}
	return out
}

func splitDotPath(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ".")
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func jsonGetPath(v any, path []string) (any, bool) {
	cur := v
	for _, seg := range path {
		switch node := cur.(type) {
		case map[string]any:
			nv, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = nv
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func jsonSetKey(v any, key string, val any) any {
	m, ok := v.(map[string]any)
	if !ok {
		m = map[string]any{}
	}
	m[key] = val
	return m
}

func jsonDeleteKey(v any, key string) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	delete(m, key)
	return m
}

func jsonAppendItem(v any, item any) any {
	if arr, ok := v.([]any); ok {
		return append(arr, item)
	}
	return v
}

func jsonReplaceValue(v any, old, new any) (any, bool) {
	switch node := v.(type) {
	case []any:
		changed := false
		for i, item := range node {
			if jsonEqual(item, old) {
				node[i] = new
				changed = true
			}
		}
		return node, changed
	case map[string]any:
		changed := false
		for k, item := range node {
			if jsonEqual(item, old) {
				node[k] = new
				changed = true
			}
		}
		return node, changed
	}
	return v, false
}

func jsonEqual(a, b any) bool {
	as, aok := a.(string)
	bs, bok := b.(string)
	if aok && bok {
		return as == bs
	}
	af, aok2 := jsonNumber(a)
	bf, bok2 := jsonNumber(b)
	if aok2 && bok2 {
		return af == bf
	}
	return jsonToStr(a) == jsonToStr(b)
}

func jsonNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func jsonLen(v any) int {
	switch x := v.(type) {
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	case string:
		if strings.TrimSpace(x) == "" {
			return 0
		}
		return len([]rune(x))
	}
	return 0
}

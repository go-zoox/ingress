package compression

import (
	"strconv"
	"strings"
)

// negotiate picks the accepted coding with the highest q-value; equal q-values
// are broken by the server-side preference order (algorithms slice order).
// Identity is returned when nothing is acceptable.
func negotiate(acceptEncoding string, algorithms []Coding) Coding {
	if strings.TrimSpace(acceptEncoding) == "" {
		return Identity
	}
	if len(algorithms) == 0 {
		algorithms = DefaultAlgorithms
	}
	q := parseAcceptEncoding(acceptEncoding)
	best := Identity
	bestQ := 0.0
	for _, coding := range algorithms {
		cq := qualityFor(q, string(coding))
		if cq <= 0 {
			continue
		}
		if cq > bestQ {
			best = coding
			bestQ = cq
		}
	}
	return best
}

// parseAcceptEncoding parses an Accept-Encoding header into coding -> q.
// The special "*" key carries the default quality for unlisted codings.
// Tokens with a malformed q-value are ignored (treated as not acceptable).
func parseAcceptEncoding(header string) map[string]float64 {
	out := make(map[string]float64)
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segments := strings.Split(part, ";")
		coding := strings.ToLower(strings.TrimSpace(segments[0]))
		if coding == "" {
			continue
		}
		q := 1.0
		valid := true
		for _, param := range segments[1:] {
			param = strings.TrimSpace(param)
			if len(param) < 2 || !strings.EqualFold(param[:2], "q=") {
				continue
			}
			value := strings.TrimSpace(param[2:])
			parsed, err := strconv.ParseFloat(value, 64)
			if err != nil || parsed < 0 || parsed > 1 {
				valid = false
				break
			}
			q = parsed
		}
		if !valid {
			continue
		}
		if existing, ok := out[coding]; !ok || q > existing {
			out[coding] = q
		}
	}
	return out
}

// qualityFor returns the effective q-value for one coding, honouring "*".
func qualityFor(q map[string]float64, coding string) float64 {
	if v, ok := q[coding]; ok {
		return v
	}
	if v, ok := q["*"]; ok {
		return v
	}
	return 0
}

// IsAcceptable reports whether the client explicitly accepts a coding.
// An empty Accept-Encoding is treated as "not requested" (false).
func IsAcceptable(acceptEncoding string, coding Coding) bool {
	if coding == Identity {
		return true
	}
	if strings.TrimSpace(acceptEncoding) == "" {
		return false
	}
	return qualityFor(parseAcceptEncoding(acceptEncoding), string(coding)) > 0
}

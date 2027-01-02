// Package installcode identifies reserved root paths without matching SPA routes.
package installcode

func Valid(code string) bool {
	if len(code) != 5 {
		return false
	}
	var upper, lower, digit bool
	for _, c := range code {
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= '0' && c <= '9':
			digit = true
		default:
			return false
		}
	}
	return upper && lower && digit
}

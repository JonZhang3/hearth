package core

// SameValue reports whether two optional values are both absent or equal.
func SameValue[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

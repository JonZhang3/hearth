//go:build !darwin

package runtime

import "fmt"

func newProviderCollation(locale string) (func(string, string) int, func(), error) {
	return nil, nil, fmt.Errorf("native Provider collation is not implemented on this platform")
}

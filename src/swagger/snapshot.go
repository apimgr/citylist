package swagger

import _ "embed"

//go:embed openapi.json
var openAPISnapshot []byte

// OpenAPISnapshot returns an independent copy of the committed API document.
func OpenAPISnapshot() []byte {
	return append([]byte(nil), openAPISnapshot...)
}

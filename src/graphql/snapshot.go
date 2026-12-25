package graphql

import _ "embed"

//go:embed schema.graphql
var embeddedSchemaDocument string

// EmbeddedSchemaDocument returns the committed API schema snapshot.
func EmbeddedSchemaDocument() string {
	return embeddedSchemaDocument
}

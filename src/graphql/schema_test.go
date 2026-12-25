package graphql

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/apimgr/citylist/src/common/i18n"
)

type routeExecutorFunc func(context.Context, string, map[string]any) (json.RawMessage, error)

func (f routeExecutorFunc) ExecuteGraphQLRoute(ctx context.Context, operationID string, args map[string]any) (json.RawMessage, error) {
	return f(ctx, operationID, args)
}

func TestEmbeddedSchemaMatchesCodeFirstSource(t *testing.T) {
	if generated := SchemaDocument(); generated != EmbeddedSchemaDocument() {
		t.Fatal("embedded GraphQL schema differs from the code-first schema")
	}
}

func TestSchemaDescriptionsUseRequestedLanguage(t *testing.T) {
	query := `{ __schema { types { name description fields { name description } } } }`
	for _, lang := range []string{"en", "es"} {
		schema := NewSchemaForLanguage(lang, nil)
		result := schema.Exec(context.Background(), query, "", nil)
		if len(result.Errors) != 0 {
			t.Fatalf("%s introspection errors = %#v", lang, result.Errors)
		}
		var introspection struct {
			Schema struct {
				Types []struct {
					Name        string  `json:"name"`
					Description *string `json:"description"`
					Fields      []struct {
						Name        string  `json:"name"`
						Description *string `json:"description"`
					} `json:"fields"`
				} `json:"types"`
			} `json:"__schema"`
		}
		if err := json.Unmarshal(result.Data, &introspection); err != nil {
			t.Fatal(err)
		}
		descriptions := make(map[string]string)
		for _, typeInfo := range introspection.Schema.Types {
			if strings.HasPrefix(typeInfo.Name, "__") || typeInfo.Name == "String" || typeInfo.Name == "Boolean" || typeInfo.Name == "Int" || typeInfo.Name == "Float" || typeInfo.Name == "ID" {
				continue
			}
			if typeInfo.Description == nil || strings.TrimSpace(*typeInfo.Description) == "" {
				t.Errorf("%s type %s has no description", lang, typeInfo.Name)
			} else if strings.HasPrefix(*typeInfo.Description, "graphql.schema.") {
				t.Errorf("%s type %s leaked a translation key: %s", lang, typeInfo.Name, *typeInfo.Description)
			} else {
				descriptions["types."+typeInfo.Name] = *typeInfo.Description
			}
			for _, field := range typeInfo.Fields {
				if field.Description == nil || strings.TrimSpace(*field.Description) == "" {
					t.Errorf("%s field %s.%s has no description", lang, typeInfo.Name, field.Name)
				} else if strings.HasPrefix(*field.Description, "graphql.schema.") {
					t.Errorf("%s field %s.%s leaked a translation key: %s", lang, typeInfo.Name, field.Name, *field.Description)
				} else {
					if typeInfo.Name == "Query" {
						descriptions["queries."+field.Name] = *field.Description
					} else {
						descriptions["fields."+typeInfo.Name+"."+field.Name] = *field.Description
					}
				}
			}
		}
		if got, want := descriptions["types.Query"], i18n.Translate(lang, "graphql.schema.types.Query"); got != want {
			t.Errorf("%s Query description = %q, want %q", lang, got, want)
		}
		if got, want := descriptions["queries.cities"], i18n.Translate(lang, "graphql.schema.queries.cities"); got != want {
			t.Errorf("%s cities field description = %q, want %q", lang, got, want)
		}
		if got, want := descriptions["fields.City.id"], i18n.Translate(lang, "graphql.schema.fields.city_id"); got != want {
			t.Errorf("%s City.id description = %q, want %q", lang, got, want)
		}
	}
}

func TestPublicReadFieldsUseRegisteredOperationIDs(t *testing.T) {
	called := []string{}
	executor := routeExecutorFunc(func(_ context.Context, operationID string, _ map[string]any) (json.RawMessage, error) {
		called = append(called, operationID)
		switch operationID {
		case "getCities":
			return json.RawMessage(`{"cities":[{"id":1,"name":"London","country":"GB","coord":{"lat":51.5,"lon":-0.1}}],"pagination":{"page":1,"limit":1,"total":1,"total_pages":1,"has_next":false,"has_prev":false}}`), nil
		case "getZipcode":
			return json.RawMessage(`{"zip":"10001","city":"New York","state":"NY","lat":40.75,"lon":-73.99}`), nil
		default:
			return nil, nil
		}
	})
	schema := NewSchemaForLanguageWithExecutor("en", nil, nil, executor)
	response := schema.Exec(context.Background(), `{ cities(page: 1, limit: 1) { cities { id name country coord { lat lon } } } zipcode(zip: "10001") { zip city state lat lon } }`, "", nil)
	if len(response.Errors) != 0 {
		t.Fatalf("query errors = %#v", response.Errors)
	}
	var data map[string]interface{}
	if err := json.Unmarshal(response.Data, &data); err != nil {
		t.Fatal(err)
	}
	if data["cities"] == nil || data["zipcode"] == nil {
		t.Fatalf("query result missing expected data: %s", response.Data)
	}
	sort.Strings(called)
	if strings.Join(called, ",") != "getCities,getZipcode" {
		t.Fatalf("route calls = %v", called)
	}
	if len(schema.Exec(context.Background(), `mutation { deleteCity(id: 1) }`, "", nil).Errors) == 0 {
		t.Fatal("schema should not expose mutations")
	}
}

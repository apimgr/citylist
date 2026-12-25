package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/apimgr/citylist/src/cities"
	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/zipcodes"
	graphqlgophers "github.com/graph-gophers/graphql-go"
)

func schemaDescription(lang, key string) string {
	translationKey := "graphql.schema." + key
	description := i18n.Translate(lang, translationKey)
	if description == translationKey {
		fallback := "fields.generated"
		if strings.HasPrefix(key, "types.") {
			fallback = "types.generated"
		} else if strings.HasPrefix(key, "queries.") {
			fallback = "queries.generated"
		}
		description = i18n.Translate(lang, "graphql.schema."+fallback)
	}
	value, _ := json.Marshal(description)
	return string(value)
}

func schemaSDL(lang string) string {
	return generatedSchemaSDL(lang)
}

func generatedSchemaSDL(lang string) string {
template := `
type Query {
  apiAutodiscover: AutoDiscover!
  health: Health!
  api: APIInfo!
  homepage: Homepage!
  cities(page: Int, limit: Int): CityPage!
  searchCities(q: String!, country: String, limit: Int): [City!]!
  city(id: Int!): City
  citiesByCountry(code: String!, limit: Int): [City!]!
  nearestCity(latitude: Float!, longitude: Float!): NearestCity!
  nearbyCities(lat: Float!, lon: Float!, radius: Float, limit: Int): [NearbyCity!]!
  zipcode(zip: String!): Zipcode
  searchZipcodes(q: String!, state: String, limit: Int): [Zipcode!]!
  zipcodesByState(state: String!, page: Int, limit: Int): [Zipcode!]!
  nearbyZipcodes(lat: Float!, lon: Float!, radiusKm: Float!, limit: Int): [NearbyZipcode!]!
  stats: Stats!
  count: Count!
  random: City
  serverAbout: PageDocument!
  serverHelp: HelpDocument!
  serverHelpMcp: PageDocument!
  serverDpo: DPO!
  serverSecurityPolicy: SecurityPolicy!
  serverSecurityThanks: SecurityThanks!
  serverTerms: PageDocument!
}

type City {
  id: Int64!
  name: String!
  country: String!
  coord: Coordinates!
}
type Zipcode {
  zip: String!
  city: String!
  state: String!
  lat: Float!
  lon: Float!
}
type Coordinates {
  lat: Float!
  lon: Float!
}
type CityPage { cities: [City!]!, pagination: Pagination! }
type Pagination { page: Int!, limit: Int!, total: Int64!, totalPages: Int!, hasNext: Boolean!, hasPrev: Boolean! }
type NearestCity { city: City!, distance: Float!, coordinates: QueryCoordinates! }
type QueryCoordinates { latitude: Float!, longitude: Float! }
type NearbyCity { id: Int64!, name: String!, country: String!, coord: Coordinates!, distance: Float! }
type NearbyZipcode { zip: String!, city: String!, state: String!, lat: Float!, lon: Float!, distanceKm: Float! }
type Stats { totalCities: Int64!, totalCountries: Int64!, version: String!, dataSource: String! }
type Count { count: Int64! }
type APIInfo { name: String!, version: String!, description: String!, endpoints: [String!]! }
type AutoDiscover { server: AutoDiscoverServer!, cliVersions: [CLIVersionEntry!]!, cliMinVersion: String }
type AutoDiscoverServer { name: String!, version: String!, build: Build!, apiVersion: String!, domain: String }
type Build { commit: String!, date: String! }
type CLIVersionEntry { key: String!, value: CLIBinaryVersion! }
type CLIBinaryVersion { version: String!, sha256: String! }
type Health {
  project: HealthProject!, status: String!, pendingRestart: Boolean, restartReason: [String!], degradedReasons: [String!],
  version: String!, goVersion: String!, build: Build!, uptime: String!, mode: String!, timestamp: String!,
  features: HealthFeatures!, checks: [HealthCheckEntry!]!, stats: [HealthStatEntry!]!
}
type HealthProject { name: String!, tagline: String!, description: String! }
type HealthFeatures { tor: OverlayFeature!, i2p: OverlayFeature!, geoip: String!, database: HealthDatabaseFeature }
type HealthDatabaseFeature { fallback: Boolean! }
type OverlayFeature { enabled: Boolean!, running: Boolean!, state: String!, status: String!, hostname: String!, provider: String }
type HealthCheckEntry { name: String!, status: String!, message: String! }
type HealthStatEntry { name: String!, value: Int64! }
type Homepage { title: String!, description: String!, badge: HomepageBadge, leadComponent: String, actions: [HomepageAction!]!, stats: [HomepageStat!]!, sections: [HomepageSection!]! }
type HomepageBadge { label: String!, status: String! }
type HomepageAction { id: String!, label: String!, url: String!, primary: Boolean! }
type HomepageStat { id: String!, label: String!, value: String! }
type HomepageSection { id: String!, title: String!, description: String!, items: [HomepageItem!], commands: [HomepageCommand!] }
type HomepageItem { id: String!, label: String!, url: String, description: String! }
type HomepageCommand { id: String!, lang: String!, command: String! }
type PageDocument { title: String!, content: String!, format: String! }
type HelpDocument { title: String!, content: String!, format: String!, pages: [HelpPage!]! }
type HelpPage { title: String!, path: String! }
type DPO { name: String!, email: String!, privacyUrl: String! }
type SecurityPolicy { policy: String! }
type SecurityThanks { entries: [SecurityThanksEntry!]! }
type SecurityThanksEntry { credit: String!, date: String!, severity: String! }
scalar Int64
`
	return addGraphQLDescriptions(lang, template)
}

func addGraphQLDescriptions(lang, document string) string {
	var output strings.Builder
	for len(document) > 0 {
		lineEnd := strings.IndexByte(document, '\n')
		if lineEnd < 0 {
			lineEnd = len(document)
		}
		line := document[:lineEnd]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "scalar ") {
			name := strings.Fields(trimmed)[1]
			output.WriteString(schemaDescription(lang, "types."+name))
			output.WriteByte('\n')
			output.WriteString(line)
			if lineEnd < len(document) {
				output.WriteByte('\n')
				document = document[lineEnd+1:]
			} else {
				break
			}
			continue
		}
		if strings.HasPrefix(trimmed, "type ") && strings.Contains(trimmed, "{") {
			name := strings.Fields(trimmed)[1]
			output.WriteString(schemaDescription(lang, "types."+name))
			output.WriteByte('\n')
			open := strings.IndexByte(line, '{')
			bodyStart := open + 1
			bodyEnd := bodyStart
			closingLineEnd := lineEnd
			for {
				if close := strings.IndexByte(document[bodyEnd:], '}'); close >= 0 {
					bodyEnd += close
					if bodyEnd <= lineEnd || !strings.Contains(document[bodyStart:lineEnd], "{") {
						closingLineEnd = bodyEnd
						break
					}
				}
				if lineEnd >= len(document) {
					output.WriteString(document[:lineEnd])
					return output.String()
				}
				lineEnd = strings.IndexByte(document[bodyEnd:], '\n')
				if lineEnd < 0 {
					lineEnd = len(document)
				} else {
					lineEnd += bodyEnd
				}
				bodyEnd = lineEnd
			}
			body := document[bodyStart:closingLineEnd]
			output.WriteString(line[:bodyStart])
			output.WriteString(addGraphQLFieldDescriptions(lang, name, body))
			output.WriteByte('}')
			document = document[closingLineEnd+1:]
			if len(document) > 0 && document[0] == '\n' {
				document = document[1:]
				output.WriteByte('\n')
			}
			continue
		}
		output.WriteString(line)
		if lineEnd < len(document) {
			output.WriteByte('\n')
			document = document[lineEnd+1:]
		} else {
			break
		}
	}
	return output.String()
}

func addGraphQLFieldDescriptions(lang, typeName, body string) string {
	var output strings.Builder
	argumentDepth := 0
	for index := 0; index < len(body); {
		if argumentDepth == 0 && isGraphQLNameStart(body[index]) {
			end := index + 1
			for end < len(body) && isGraphQLNameByte(body[end]) {
				end++
			}
			fieldName := body[index:end]
			probe := end
			for probe < len(body) && (body[probe] == ' ' || body[probe] == '\t' || body[probe] == '\n' || body[probe] == '\r') {
				probe++
			}
			if probe < len(body) && body[probe] == '(' {
				depth := 1
				probe++
				for probe < len(body) && depth > 0 {
					if body[probe] == '(' {
						depth++
					} else if body[probe] == ')' {
						depth--
					}
					probe++
				}
				for probe < len(body) && (body[probe] == ' ' || body[probe] == '\t' || body[probe] == '\n' || body[probe] == '\r') {
					probe++
				}
			}
			if probe < len(body) && body[probe] == ':' {
				key := "queries." + fieldName
				if typeName != "Query" {
					key = "fields." + graphqlTypeFieldKey(typeName, fieldName)
				}
				output.WriteString(schemaDescription(lang, key))
				output.WriteByte('\n')
				if index < len(body) && body[index] != '\n' {
					output.WriteString("  ")
				}
			}
			output.WriteString(body[index:end])
			index = end
			continue
		}
		if body[index] == '(' {
			argumentDepth++
		} else if body[index] == ')' && argumentDepth > 0 {
			argumentDepth--
		}
		output.WriteByte(body[index])
		index++
	}
	return output.String()
}

func graphqlTypeFieldKey(typeName, fieldName string) string {
	var key strings.Builder
	for index, value := range typeName {
		if value >= 'A' && value <= 'Z' {
			if index > 0 {
				key.WriteByte('_')
			}
			key.WriteRune(value + ('a' - 'A'))
		} else {
			key.WriteRune(value)
		}
	}
	key.WriteByte('_')
	for index, value := range fieldName {
		if value >= 'A' && value <= 'Z' {
			if index > 0 {
				key.WriteByte('_')
			}
			key.WriteRune(value + ('a' - 'A'))
		} else {
			key.WriteRune(value)
		}
	}
	return key.String()
}

func isGraphQLNameStart(value byte) bool {
	return value == '_' || value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z'
}

func isGraphQLNameByte(value byte) bool {
	return isGraphQLNameStart(value) || value >= '0' && value <= '9'
}

// SchemaDocument returns the canonical source schema for snapshot generation.
func SchemaDocument() string {
	return generatedSchemaSDL("en")
}

// NewSchema creates the read-only city query schema.
func NewSchema(service *cities.Service, postal ...*zipcodes.Service) *graphqlgophers.Schema {
	return NewSchemaForLanguage("en", service, postal...)
}

// NewSchemaForLanguage creates a read-only city query schema with localized descriptions.
func NewSchemaForLanguage(lang string, service *cities.Service, postal ...*zipcodes.Service) *graphqlgophers.Schema {
	return NewSchemaForLanguageWithExecutor(lang, service, firstPostal(postal), nil)
}

// NewSchemaForLanguageWithExecutor creates typed public API fields backed by the
// same registered GET handlers used by REST.
func NewSchemaForLanguageWithExecutor(lang string, service *cities.Service, postal *zipcodes.Service, executor RouteExecutor) *graphqlgophers.Schema {
	return graphqlgophers.MustParseSchema(schemaSDL(lang), &queryResolver{service: service, postal: postal, executor: executor}, graphqlgophers.MaxDepth(8), graphqlgophers.UseStringDescriptions(), graphqlgophers.UseFieldResolvers())
}

func firstPostal(postal []*zipcodes.Service) *zipcodes.Service {
	var postalService *zipcodes.Service
	if len(postal) > 0 {
		postalService = postal[0]
	}
	return postalService
}

// RouteExecutor executes an eligible public GET operation by its stable operationId.
type RouteExecutor interface {
	ExecuteGraphQLRoute(context.Context, string, map[string]any) (json.RawMessage, error)
}

type queryResolver struct {
	service  *cities.Service
	postal   *zipcodes.Service
	executor RouteExecutor
}

func (r *queryResolver) execute(ctx context.Context, operationID string, args map[string]any, target any) error {
	if r.executor == nil {
		return errors.New("public API resolver is unavailable")
	}
	content, err := r.executor.ExecuteGraphQLRoute(ctx, operationID, args)
	if err != nil {
		return err
	}
	return json.Unmarshal(content, target)
}

func (r *queryResolver) APIAutodiscover(ctx context.Context) (*autoDiscoverResolver, error) {
	value := &autoDiscoverResolver{}
	err := r.execute(ctx, "getApiAutodiscover", nil, value)
	return value, err
}

func (r *queryResolver) Health(ctx context.Context) (*healthResolver, error) {
	value := &healthResolver{}
	err := r.execute(ctx, "getHealth", nil, value)
	return value, err
}

func (r *queryResolver) API(ctx context.Context) (*apiInfoResolver, error) {
	value := &apiInfoResolver{}
	err := r.execute(ctx, "getAPI", nil, value)
	return value, err
}

func (r *queryResolver) Homepage(ctx context.Context) (*homepageResolver, error) {
	value := &homepageResolver{}
	err := r.execute(ctx, "getHomepage", nil, value)
	return value, err
}

func (r *queryResolver) Cities(ctx context.Context, args struct{ Page, Limit *int32 }) (*cityPageResolver, error) {
	value := &cityPageResolver{}
	err := r.execute(ctx, "getCities", optionalArguments(map[string]any{"page": args.Page, "limit": args.Limit}), value)
	return value, err
}

func (r *queryResolver) SearchCities(ctx context.Context, args struct {
	Q       string
	Country *string
	Limit   *int32
}) ([]*cityResolver, error) {
	var records []cities.City
	err := r.execute(ctx, "getSearchCities", optionalArguments(map[string]any{"q": args.Q, "country": args.Country, "limit": args.Limit}), &records)
	return cityResolvers(records), err
}

func (r *queryResolver) City(ctx context.Context, args struct{ ID int32 }) (*cityResolver, error) {
	var record cities.City
	err := r.execute(ctx, "getCity", map[string]any{"id": args.ID}, &record)
	if err != nil {
		return nil, err
	}
	return &cityResolver{city: record}, nil
}

func (r *queryResolver) CitiesByCountry(ctx context.Context, args struct {
	Code  string
	Limit *int32
}) ([]*cityResolver, error) {
	var records []cities.City
	err := r.execute(ctx, "getCitiesByCountry", optionalArguments(map[string]any{"code": args.Code, "limit": args.Limit}), &records)
	return cityResolvers(records), err
}

func (r *queryResolver) NearestCity(ctx context.Context, args struct{ Latitude, Longitude float64 }) (*nearestCityResolver, error) {
	value := &nearestCityResolver{}
	err := r.execute(ctx, "getNearestCity", map[string]any{"latitude": args.Latitude, "longitude": args.Longitude}, value)
	return value, err
}

func (r *queryResolver) NearbyCities(ctx context.Context, args struct {
	Lat, Lon float64
	Radius   *float64
	Limit    *int32
}) ([]*nearbyCityResolver, error) {
	var records []*nearbyCityResolver
	err := r.execute(ctx, "getNearbyCities", optionalArguments(map[string]any{"lat": args.Lat, "lon": args.Lon, "radius": args.Radius, "limit": args.Limit}), &records)
	return records, err
}

func (r *queryResolver) Zipcode(ctx context.Context, args struct{ Zip string }) (*zipcodeResolver, error) {
	var record zipcodes.Record
	err := r.execute(ctx, "getZipcode", map[string]any{"zip": args.Zip}, &record)
	if err != nil {
		return nil, err
	}
	return &zipcodeResolver{record: record}, nil
}

func (r *queryResolver) SearchZipcodes(ctx context.Context, args struct {
	Q     string
	State *string
	Limit *int32
}) ([]*zipcodeResolver, error) {
	var records []zipcodes.Record
	err := r.execute(ctx, "getSearchZipcodes", optionalArguments(map[string]any{"q": args.Q, "state": args.State, "limit": args.Limit}), &records)
	return zipcodeResolvers(records), err
}

func (r *queryResolver) ZipcodesByState(ctx context.Context, args struct {
	State string
	Page  *int32
	Limit *int32
}) ([]*zipcodeResolver, error) {
	var records []zipcodes.Record
	err := r.execute(ctx, "getZipcodesByState", optionalArguments(map[string]any{"state": args.State, "page": args.Page, "limit": args.Limit}), &records)
	return zipcodeResolvers(records), err
}

func (r *queryResolver) NearbyZipcodes(ctx context.Context, args struct {
	Lat, Lon  float64
	RadiusKm  float64
	Limit     *int32
}) ([]*nearbyZipcodeResolver, error) {
	var records []*nearbyZipcodeResolver
	err := r.execute(ctx, "getNearbyZipcodes", optionalArguments(map[string]any{"lat": args.Lat, "lon": args.Lon, "radiusKm": args.RadiusKm, "limit": args.Limit}), &records)
	return records, err
}

func (r *queryResolver) Stats(ctx context.Context) (*statsResolver, error) {
	value := &statsResolver{}
	err := r.execute(ctx, "getStats", nil, value)
	return value, err
}

func (r *queryResolver) Count(ctx context.Context) (*countResolver, error) {
	value := &countResolver{}
	err := r.execute(ctx, "getCount", nil, value)
	return value, err
}

func (r *queryResolver) Random(ctx context.Context) (*cityResolver, error) {
	var record cities.City
	err := r.execute(ctx, "getRandom", nil, &record)
	if err != nil {
		return nil, err
	}
	return &cityResolver{city: record}, nil
}

func (r *queryResolver) ServerAbout(ctx context.Context) (*pageDocumentResolver, error) {
	value := &pageDocumentResolver{}
	err := r.execute(ctx, "getServerAbout", nil, value)
	return value, err
}

func (r *queryResolver) ServerHelp(ctx context.Context) (*helpDocumentResolver, error) {
	value := &helpDocumentResolver{}
	err := r.execute(ctx, "getServerHelp", nil, value)
	return value, err
}

func (r *queryResolver) ServerHelpMcp(ctx context.Context) (*pageDocumentResolver, error) {
	value := &pageDocumentResolver{}
	err := r.execute(ctx, "getServerHelpMcp", nil, value)
	return value, err
}

func (r *queryResolver) ServerDpo(ctx context.Context) (*dpoResolver, error) {
	value := &dpoResolver{}
	err := r.execute(ctx, "getServerDpo", nil, value)
	return value, err
}

func (r *queryResolver) ServerSecurityPolicy(ctx context.Context) (*securityPolicyResolver, error) {
	value := &securityPolicyResolver{}
	err := r.execute(ctx, "getServerSecurityPolicy", nil, value)
	return value, err
}

func (r *queryResolver) ServerSecurityThanks(ctx context.Context) (*securityThanksResolver, error) {
	value := &securityThanksResolver{}
	err := r.execute(ctx, "getServerSecurityThanks", nil, value)
	return value, err
}

func (r *queryResolver) ServerTerms(ctx context.Context) (*pageDocumentResolver, error) {
	value := &pageDocumentResolver{}
	err := r.execute(ctx, "getServerTerms", nil, value)
	return value, err
}

func optionalArguments(arguments map[string]any) map[string]any {
	for key, value := range arguments {
		if value == nil {
			delete(arguments, key)
		}
	}
	return arguments
}

func cityResolvers(records []cities.City) []*cityResolver {
	result := make([]*cityResolver, len(records))
	for index := range records {
		result[index] = &cityResolver{city: records[index]}
	}
	return result
}

func zipcodeResolvers(records []zipcodes.Record) []*zipcodeResolver {
	result := make([]*zipcodeResolver, len(records))
	for index := range records {
		result[index] = &zipcodeResolver{record: records[index]}
	}
	return result
}

type cityPageResolver struct {
	Cities     []*cityResolver    `json:"cities"`
	Pagination *paginationResolver `json:"pagination"`
}

func (r *cityPageResolver) UnmarshalJSON(data []byte) error {
	var value struct {
		Cities     []cities.City       `json:"cities"`
		Pagination *paginationResolver `json:"pagination"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	r.Cities = cityResolvers(value.Cities)
	r.Pagination = value.Pagination
	return nil
}

type paginationResolver struct {
	Page       int32 `json:"page"`
	Limit      int32 `json:"limit"`
	Total      Int64 `json:"total"`
	TotalPages int32 `graphql:"totalPages" json:"total_pages"`
	HasNext    bool  `graphql:"hasNext" json:"has_next"`
	HasPrev    bool  `graphql:"hasPrev" json:"has_prev"`
}

type nearestCityResolver struct {
	City        *cityResolver             `json:"city"`
	Distance    float64                   `json:"distance"`
	Coordinates *queryCoordinatesResolver `json:"coordinates"`
}

type queryCoordinatesResolver struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type nearbyCityResolver struct {
	ID       Int64                `json:"id"`
	Name     string               `json:"name"`
	Country  string               `json:"country"`
	Coord    *coordinatesResolver `json:"coord"`
	Distance float64              `json:"distance"`
}

type nearbyZipcodeResolver struct {
	Zip        string  `json:"zip"`
	City       string  `json:"city"`
	State      string  `json:"state"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	DistanceKM float64 `graphql:"distanceKm" json:"distance_km"`
}

type statsResolver struct {
	TotalCities    Int64  `graphql:"totalCities" json:"total_cities"`
	TotalCountries Int64  `graphql:"totalCountries" json:"total_countries"`
	Version        string `json:"version"`
	DataSource     string `graphql:"dataSource" json:"data_source"`
}

type countResolver struct {
	Count Int64 `json:"count"`
}

type apiInfoResolver struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Endpoints   []string `json:"endpoints"`
}

type autoDiscoverResolver struct {
	Server        *autoDiscoverServerResolver `json:"server"`
	CLIVersions   []*stringEntryResolver       `graphql:"cliVersions" json:"cli_versions"`
	CLIMinVersion *string                      `graphql:"cliMinVersion" json:"cli_min_version"`
}

type autoDiscoverServerResolver struct {
	Name       string       `json:"name"`
	Version    string       `json:"version"`
	Build      *buildResolver `json:"build"`
	APIVersion string       `graphql:"apiVersion" json:"api_version"`
	Domain     *string      `json:"domain"`
}

type buildResolver struct {
	Commit string `json:"commit"`
	Date   string `json:"date"`
}

type stringEntryResolver struct {
	Key   string                  `json:"key"`
	Value *cliBinaryVersionResolver `json:"value"`
}

type cliBinaryVersionResolver struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type healthResolver struct {
	Project         *healthProjectResolver  `json:"project"`
	Status          string                  `json:"status"`
	PendingRestart  *bool                   `graphql:"pendingRestart" json:"pending_restart"`
	RestartReason   *[]string               `graphql:"restartReason" json:"restart_reason"`
	DegradedReasons *[]string               `graphql:"degradedReasons" json:"degraded_reasons"`
	Version         string                  `json:"version"`
	GoVersion       string                  `graphql:"goVersion" json:"go_version"`
	Build           *buildResolver          `json:"build"`
	Uptime          string                  `json:"uptime"`
	Mode            string                  `json:"mode"`
	Timestamp       string                  `json:"timestamp"`
	Features        *healthFeaturesResolver `json:"features"`
	Checks          []*healthCheckResolver  `json:"checks"`
	Stats           []*healthStatResolver   `json:"stats"`
}

type healthProjectResolver struct {
	Name        string `json:"name"`
	Tagline     string `json:"tagline"`
	Description string `json:"description"`
}

type healthFeaturesResolver struct {
	Tor   *overlayFeatureResolver `json:"tor"`
	I2P   *overlayFeatureResolver `json:"i2p"`
	GeoIP string `graphql:"geoip" json:"geoip"`
	Database *healthDatabaseFeatureResolver `json:"database"`
}

type healthDatabaseFeatureResolver struct {
	Fallback bool `json:"fallback"`
}

type overlayFeatureResolver struct {
	Enabled  bool    `json:"enabled"`
	Running  bool    `json:"running"`
	State    string  `json:"state"`
	Status   string  `json:"status"`
	Hostname string  `json:"hostname"`
	Provider *string `json:"provider"`
}

type healthCheckResolver struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type healthStatResolver struct {
	Name  string `json:"name"`
	Value Int64  `json:"value"`
}

type Int64 int64

func (Int64) ImplementsGraphQLType(name string) bool { return name == "Int64" }
func (v *Int64) UnmarshalGraphQL(input any) error {
	switch value := input.(type) {
	case int32:
		*v = Int64(value)
	case int64:
		*v = Int64(value)
	default:
		return fmt.Errorf("Int64 expects an integer, got %T", input)
	}
	return nil
}
func (v Int64) String() string                       { return fmt.Sprint(int64(v)) }
func (v Int64) MarshalJSON() ([]byte, error)          { return []byte(strconv.FormatInt(int64(v), 10)), nil }

type homepageResolver struct {
	Title         string                   `json:"title"`
	Description   string                   `json:"description"`
	Badge         *homepageBadgeResolver   `json:"badge"`
	LeadComponent *string                  `graphql:"leadComponent" json:"lead_component"`
	Actions       []*homepageActionResolver `json:"actions"`
	Stats         []*homepageStatResolver   `json:"stats"`
	Sections      []*homepageSectionResolver `json:"sections"`
}

type homepageBadgeResolver struct {
	Label  string `json:"label"`
	Status string `json:"status"`
}

type homepageActionResolver struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	URL     string `json:"url"`
	Primary bool   `json:"primary"`
}

type homepageStatResolver struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
}

type homepageSectionResolver struct {
	ID          string                    `json:"id"`
	Title       string                    `json:"title"`
	Description string                    `json:"description"`
	Items       *[]*homepageItemResolver   `json:"items"`
	Commands    *[]*homepageCommandResolver `json:"commands"`
}

type homepageItemResolver struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	URL         *string `json:"url"`
	Description string  `json:"description"`
}

type homepageCommandResolver struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	Command string `json:"command"`
}

type pageDocumentResolver struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Format  string `json:"format"`
}

type helpDocumentResolver struct {
	Title   string               `json:"title"`
	Content string               `json:"content"`
	Format  string               `json:"format"`
	Pages   []*helpPageResolver  `json:"pages"`
}

type helpPageResolver struct {
	Title string `json:"title"`
	Path  string `json:"path"`
}

type dpoResolver struct {
	Name       string `json:"name"`
	Email      string `json:"email"`
	PrivacyURL string `graphql:"privacyUrl" json:"privacy_url"`
}

type securityPolicyResolver struct {
	Policy string `json:"policy"`
}

type securityThanksResolver struct {
	Entries []*securityThanksEntryResolver `json:"entries"`
}

type securityThanksEntryResolver struct {
	Credit   string `json:"credit"`
	Date     string `json:"date"`
	Severity string `json:"severity"`
}

type zipcodeResolver struct{ record zipcodes.Record }

func (r *zipcodeResolver) Zip() string   { return r.record.ZIP }
func (r *zipcodeResolver) City() string  { return r.record.City }
func (r *zipcodeResolver) State() string { return r.record.State }
func (r *zipcodeResolver) Lat() float64  { return r.record.Lat }
func (r *zipcodeResolver) Lon() float64  { return r.record.Lon }

type cityResolver struct {
	city cities.City
}

func (r *cityResolver) ID() Int64       { return Int64(r.city.ID) }
func (r *cityResolver) Name() string    { return r.city.Name }
func (r *cityResolver) Country() string { return r.city.Country }
func (r *cityResolver) Coord() *coordinatesResolver {
	return &coordinatesResolver{Latitude: r.city.Coord.Lat, Longitude: r.city.Coord.Lon}
}

type coordinatesResolver struct {
	Latitude  float64 `json:"lat"`
	Longitude float64 `json:"lon"`
}

func (r *coordinatesResolver) Lat() float64 { return r.Latitude }
func (r *coordinatesResolver) Lon() float64 { return r.Longitude }

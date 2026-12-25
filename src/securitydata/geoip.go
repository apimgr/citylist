package securitydata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/oschwald/maxminddb-golang"
)

const geoIPLatestURL = "https://github.com/sapics/ip-location-db/releases/download/latest/"

type geoIPDatabase struct {
	id       string
	file     string
	databaseType string
	address  net.IP
	lookup   any
}

type geoIPASNRecord struct {
	Number       uint32 `maxminddb:"autonomous_system_number"`
	Organization string `maxminddb:"autonomous_system_organization"`
}

type geoIPCountryRecord struct {
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

type geoIPCityRecord struct {
	CountryCode string `maxminddb:"country_code"`
}

var geoIPDatabases = []geoIPDatabase{
	{id: "asn", file: "origin-asn.mmdb", databaseType: "ASN (compat=GeoLite2-ASN)", address: net.ParseIP("8.8.8.8"), lookup: &geoIPASNRecord{}},
	{id: "country", file: "user-country.mmdb", databaseType: "Country (compat=GeoLite2-Country)", address: net.ParseIP("8.8.8.8"), lookup: &geoIPCountryRecord{}},
	{id: "city_ipv4", file: "dbip-city-ipv4.mmdb", databaseType: "city ipv4", address: net.ParseIP("8.8.8.8"), lookup: &geoIPCityRecord{}},
	{id: "city_ipv6", file: "dbip-city-ipv6.mmdb", databaseType: "city ipv6", address: net.ParseIP("2001:4860:4860::8888"), lookup: &geoIPCityRecord{}},
}

// UpdateGeoIP updates each independently published MMDB and freshness marker.
func UpdateGeoIP(ctx context.Context, directory string, client *http.Client) error {
	if client == nil {
		client = httpClient()
	} else {
		client = withHTTPSRedirects(client)
	}
	if err := os.MkdirAll(directory, 0750); err != nil {
		return fmt.Errorf("create GeoIP directory: %w", err)
	}
	var failures []error
	for _, database := range geoIPDatabases {
		if err := updateMMDB(ctx, client, directory, database); err != nil {
			failures = append(failures, fmt.Errorf("update GeoIP %s: %w", database.id, err))
		}
	}
	return errors.Join(failures...)
}

func updateMMDB(ctx context.Context, client *http.Client, directory string, database geoIPDatabase) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, geoIPLatestURL+database.file, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("download database: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download database: HTTP %d", response.StatusCode)
	}
	temporary, err := os.CreateTemp(directory, ".geoip-*.new")
	if err != nil {
		return fmt.Errorf("create staging file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0640); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("secure staging file: %w", err)
	}
	written, copyErr := io.Copy(temporary, io.LimitReader(response.Body, (512<<20)+1))
	if copyErr != nil {
		_ = temporary.Close()
		return fmt.Errorf("save database: %w", copyErr)
	}
	if written <= 0 || written > 512<<20 {
		_ = temporary.Close()
		return errors.New("database is empty or exceeds the size limit")
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("sync staging file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close staging file: %w", err)
	}
	if err := validateGeoIPDatabase(temporaryPath, database); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, filepath.Join(directory, database.file)); err != nil {
		return fmt.Errorf("replace database: %w", err)
	}
	if err := writeSourceLastUpdated(directory, database.id, time.Now().UTC()); err != nil {
		return fmt.Errorf("record database freshness: %w", err)
	}
	return nil
}

func validateGeoIPDatabase(path string, database geoIPDatabase) error {
	reader, err := maxminddb.Open(path)
	if err != nil {
		return fmt.Errorf("open database for validation: %w", err)
	}
	defer func() { _ = reader.Close() }()
	metadata := reader.Metadata
	if metadata.DatabaseType != database.databaseType || metadata.BuildEpoch == 0 || metadata.NodeCount == 0 || metadata.NodeCount > 1_000_000_000 || metadata.RecordSize < 24 || metadata.RecordSize > 32 {
		return fmt.Errorf("database metadata is invalid for %s", database.id)
	}
	if err := reader.Lookup(database.address, database.lookup); err != nil {
		return fmt.Errorf("database known-address lookup failed for %s", database.id)
	}
	return nil
}

// ValidateGeoIPDatabase checks a configured dataset using its canonical source contract.
func ValidateGeoIPDatabase(path, id string) error {
	for _, database := range geoIPDatabases {
		if database.id == id {
			return validateGeoIPDatabase(path, database)
		}
	}
	return fmt.Errorf("unknown GeoIP database id %q", id)
}

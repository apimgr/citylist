package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/apimgr/citylist/src/config"
	"github.com/apimgr/citylist/src/server/metrics"
)

type remoteSyslogSink struct {
	config   config.SyslogConfig
	network  string
	address  string
	tls      *tls.Config
	queue    chan []byte
	done     chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
	dropped  atomic.Uint64
	lastWarn atomic.Int64
}

func newRemoteSyslogSink(settings config.SyslogConfig, configDir string) (*remoteSyslogSink, error) {
	if !settings.Enabled {
		return nil, nil
	}
	transport := strings.ToLower(strings.TrimSpace(settings.Transport))
	if transport == "" {
		transport = "udp"
	}
	address := strings.TrimSpace(settings.Address)
	if address == "" {
		return nil, fmt.Errorf("log.syslog.address is required when syslog is enabled")
	}
	network := transport
	if strings.HasPrefix(address, "/") {
		if transport == "tls" {
			return nil, fmt.Errorf("log.syslog.transport tls does not support Unix sockets")
		}
		if transport == "udp" {
			network = "unixgram"
		} else if transport == "tcp" {
			network = "unix"
		} else {
			return nil, fmt.Errorf("log.syslog.transport must be udp, tcp, or tls")
		}
	} else {
		if transport != "udp" && transport != "tcp" && transport != "tls" {
			return nil, fmt.Errorf("log.syslog.transport must be udp, tcp, or tls")
		}
		defaultPort := "514"
		if transport == "tls" {
			defaultPort = "6514"
		}
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			if parsed, parseErr := netip.ParseAddr(strings.Trim(address, "[]")); parseErr == nil {
				host = parsed.String()
			} else {
				host = strings.Trim(address, "[]")
			}
			port = defaultPort
		}
		if _, err := strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("log.syslog.address has an invalid port")
		}
		portNumber, _ := strconv.Atoi(port)
		if portNumber < 1 || portNumber > 65535 {
			return nil, fmt.Errorf("log.syslog.address port is out of range")
		}
		address = net.JoinHostPort(host, port)
	}
	if transport == "tls" {
		network = "tcp"
	}
	ctx, cancel := context.WithCancel(context.Background())
	sink := &remoteSyslogSink{config: settings, network: network, address: address, queue: make(chan []byte, 1024), done: make(chan struct{}), ctx: ctx, cancel: cancel}
	if transport == "tls" {
		tlsConfig, err := syslogTLSConfig(settings, configDir, address)
		if err != nil {
			return nil, err
		}
		sink.tls = tlsConfig
	}
	go sink.run()
	return sink, nil
}

func syslogTLSConfig(settings config.SyslogConfig, configDir, address string) (*tls.Config, error) {
	serverName, _, _ := net.SplitHostPort(address)
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, InsecureSkipVerify: !settings.TLSVerifyPeer}
	if settings.TLSCAFile != "" {
		caPath := filepath.Join(configDir, "ssl", filepath.Base(settings.TLSCAFile))
		pem, err := os.ReadFile(caPath)
		if err != nil {
			return nil, fmt.Errorf("read log.syslog.tls_ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("log.syslog.tls_ca_file has no usable certificates")
		}
		tlsConfig.RootCAs = pool
		tlsConfig.InsecureSkipVerify = false
	}
	if settings.TLSClientCertFile != "" || settings.TLSClientKeyFile != "" {
		if settings.TLSClientCertFile == "" || settings.TLSClientKeyFile == "" {
			return nil, fmt.Errorf("log.syslog.tls_client_cert_file and tls_client_key_file must be configured together")
		}
		certPath := filepath.Join(configDir, "ssl", filepath.Base(settings.TLSClientCertFile))
		keyPath := filepath.Join(configDir, "ssl", filepath.Base(settings.TLSClientKeyFile))
		if err := os.Chmod(keyPath, 0600); err != nil {
			return nil, fmt.Errorf("secure syslog client key: %w", err)
		}
		certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return nil, fmt.Errorf("load syslog client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{certificate}
	}
	return tlsConfig, nil
}

func (s *remoteSyslogSink) enqueue(fields map[string]any, kind string) {
	if s == nil || kind == "debug" && !s.config.ForwardDebug {
		return
	}
	clean := metrics.DefaultLogStore.SanitizeFields(fields)
	line := formatRFC5424(clean, s.config.Facility, s.config.AppName, kind)
	select {
	case s.queue <- line:
	default:
		s.dropped.Add(1)
		if metrics.RemoteLogDropped != nil {
			metrics.RemoteLogDropped.WithLabelValues("syslog").Inc()
		}
		last := s.lastWarn.Load()
		now := time.Now().Unix()
		if now-last >= 30 && s.lastWarn.CompareAndSwap(last, now) {
			_, _ = fmt.Fprintf(os.Stderr, "WARN remote syslog queue full; dropped events=%d\n", s.dropped.Load())
		}
	}
}

func (s *remoteSyslogSink) run() {
	defer close(s.done)
	for {
		var line []byte
		select {
		case <-s.ctx.Done():
			return
		case line = <-s.queue:
		}
		delivered := false
		var sendErr error
		for attempt := 0; attempt < 3; attempt++ {
			ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		err := s.send(ctx, line)
			cancel()
			if err == nil {
				delivered = true
				break
			}
			sendErr = err
			if s.ctx.Err() != nil {
				break
			}
			if attempt < 2 {
				time.Sleep(time.Duration(1<<attempt) * 250 * time.Millisecond)
			}
		}
		if !delivered && s.ctx.Err() == nil {
			last := s.lastWarn.Load()
			now := time.Now().Unix()
			if now-last >= 30 && s.lastWarn.CompareAndSwap(last, now) {
				_, _ = fmt.Fprintf(os.Stderr, "WARN remote syslog delivery failed: %v\n", sendErr)
			}
		}
	}
}

func (s *remoteSyslogSink) send(ctx context.Context, line []byte) error {
	var connection net.Conn
	var err error
	if s.tls != nil {
		connection, err = (&tls.Dialer{NetDialer: &net.Dialer{}, Config: s.tls}).DialContext(ctx, s.network, s.address)
	} else {
		connection, err = (&net.Dialer{}).DialContext(ctx, s.network, s.address)
	}
	if err != nil {
		return err
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(2 * time.Second))
	if s.network == "tcp" || s.network == "unix" {
		framed := append([]byte(strconv.Itoa(len(line))+" "), line...)
		_, err = connection.Write(framed)
		return err
	}
	_, err = connection.Write(line)
	return err
}

func (s *remoteSyslogSink) close() {
	if s == nil {
		return
	}
	s.cancel()
	<-s.done
}

func formatRFC5424(fields map[string]any, facilityName, appName, kind string) []byte {
	facility := syslogFacility(strings.ToLower(strings.TrimSpace(facilityName)))
	severity := 6
	switch strings.ToUpper(fmt.Sprint(fields["level"])) {
	case "ERROR":
		severity = 3
	case "WARN", "WARNING":
		severity = 4
	case "DEBUG", "TRACE":
		severity = 7
	}
	stamp := fmt.Sprint(fields["time"])
	if stamp == "<nil>" || stamp == "" {
		stamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	host, _ := os.Hostname()
	appName = syslogToken(appName, "citylist")
	messageID := syslogToken(kind, "app")
	attributes := make([]string, 0, len(fields))
	for key, value := range fields {
		if key == "time" || key == "level" || key == "msg" {
			continue
		}
		attributes = append(attributes, syslogToken(key, "field")+"=\""+syslogEscape(fmt.Sprint(value))+"\"")
	}
	structured := "-"
	if len(attributes) > 0 {
		structured = "[citylist@32473 " + strings.Join(attributes, " ") + "]"
	}
	message := strings.ReplaceAll(fmt.Sprint(fields["msg"]), "\n", " ")
	return []byte(fmt.Sprintf("<%d>1 %s %s %s %d %s %s %s\n", facility*8+severity, stamp, syslogToken(host, "-"), appName, os.Getpid(), messageID, structured, message))
}

func syslogFacility(value string) int {
	if strings.HasPrefix(value, "local") && len(value) == 6 && value[5] >= '0' && value[5] <= '7' {
		return 16 + int(value[5]-'0')
	}
	facilities := map[string]int{"kern": 0, "user": 1, "mail": 2, "daemon": 3, "auth": 4, "syslog": 5, "lpr": 6, "news": 7, "uucp": 8, "cron": 9, "authpriv": 10, "ftp": 11}
	if facility, ok := facilities[value]; ok {
		return facility
	}
	return 1
}

func syslogToken(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "-" {
		return fallback
	}
	value = strings.Map(func(r rune) rune {
		if r < 33 || r > 126 || strings.ContainsRune("=[]\"", r) {
			return '_'
		}
		return r
	}, value)
	if len(value) > 48 {
		value = value[:48]
	}
	return value
}

func syslogEscape(value string) string {
	return strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "]", "\\]", "\n", " ").Replace(value)
}

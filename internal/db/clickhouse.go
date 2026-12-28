package db

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
)

// The HTTP interface gives each SELECT its own context. There is no
// server-side session, transaction or writable editor mode.
type clickHouseBackend struct {
	client                       *http.Client
	tunnel                       *sshtunnel.Tunnel
	endpoint                     url.URL
	database, username, password string
}

var errClickHouseURL = errcode.InvalidProfile.New("expected clickhouse://user@host/database with optional tls=true or tls=false")

func clickHouseConfig(dsn string) (*clickHouseBackend, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "clickhouse" || u.Hostname() == "" || u.User.Username() == "" ||
		strings.Contains(dsn, "#") || strings.Contains(u.Host, ",") || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(u.User.Username(), ":\r\n\x00") {
		return nil, errClickHouseURL
	}
	database := strings.TrimPrefix(u.Path, "/")
	if database == "" || strings.ContainsAny(database, "/\x00\r\n") {
		return nil, errClickHouseURL
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(params) > 1 || len(params) == 1 && len(params["tls"]) != 1 {
		return nil, errClickHouseURL
	}
	scheme, port := "https", "8443"
	if params.Has("tls") {
		switch params.Get("tls") {
		case "true":
		case "false":
			scheme, port = "http", "8123"
		default:
			return nil, errClickHouseURL
		}
	}
	if u.Port() != "" {
		port = u.Port()
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return nil, errClickHouseURL
	}
	password, _ := u.User.Password()
	return &clickHouseBackend{
		endpoint: url.URL{Scheme: scheme, Host: net.JoinHostPort(u.Hostname(), port), Path: "/"},
		database: database, username: u.User.Username(), password: password,
	}, nil
}

func openClickHouse(ctx context.Context, dsn string, tunnel *sshtunnel.Tunnel) (Backend, error) {
	b, err := clickHouseConfig(dsn)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second}
	if tunnel != nil {
		b.tunnel = tunnel
		transport.DialContext = tunnel.ForTarget(b.endpoint.Host).DialContext
	}
	b.client = &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	// A bare HTTP /ping does not test the credentials or database selection.
	r, err := b.ReadQuery(ctx, "SELECT currentDatabase(), getSetting('readonly')", 1)
	if err != nil || r.Truncated || len(r.Rows) != 1 || len(r.Rows[0]) != 2 ||
		r.Rows[0][0] != b.database || r.Rows[0][1] != "1" {
		b.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errcode.Classify(err, errcode.ConnectionFailed).New("cannot open a read-only ClickHouse connection, check HTTP port, TLS, credentials and database")
	}
	return b, nil
}

func (b *clickHouseBackend) Close() {
	b.client.CloseIdleConnections()
	b.tunnel.Close()
}

func (b *clickHouseBackend) Driver() string        { return "clickhouse" }
func (b *clickHouseBackend) Database() string      { return b.database }
func (b *clickHouseBackend) DefaultSchema() string { return b.database }
func (b *clickHouseBackend) Host() string          { return b.endpoint.Hostname() }

func (b *clickHouseBackend) ReadQuery(ctx context.Context, statement string, limit int) (*QueryResult, error) {
	return b.readQuery(ctx, statement, readOptions{limit: limit})
}

func (b *clickHouseBackend) ExecuteQuery(ctx context.Context, statement string) (*QueryResult, error) {
	return b.ExecuteBatches(ctx, statement, nil)
}

func (b *clickHouseBackend) ExecuteBatches(ctx context.Context, statement string, emit func(*QueryResult) error) (*QueryResult, error) {
	return b.readQuery(ctx, statement, readOptions{limit: interactiveLimit, progress: emit})
}

var clickHouseEscapeParam = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`, "\x00", `\0`)

// Multipart fields keep bound values out of SQL and HTTP request URLs.
// ClickHouse parses String query parameters in its Escaped format.
func clickHouseBody(statement string, args []any) (io.Reader, string, error) {
	if len(args) == 0 {
		return strings.NewReader(statement), "text/plain; charset=utf-8", nil
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("query", statement); err != nil {
		return nil, "", err
	}
	for i, arg := range args {
		switch arg.(type) {
		case string, int64, bool:
		default:
			return nil, "", errcode.InvalidInput.New("unsupported ClickHouse parameter type")
		}
		if err := form.WriteField("param_p"+strconv.Itoa(i+1), clickHouseEscapeParam.Replace(fmt.Sprint(arg))); err != nil {
			return nil, "", err
		}
	}
	return &body, form.FormDataContentType(), form.Close()
}

func (b *clickHouseBackend) readQuery(ctx context.Context, statement string, out readOptions) (*QueryResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !clickHouseSelect(statement) {
		return nil, errcode.InvalidInput.New("expected one ClickHouse SELECT without locks, INTO, FORMAT, TOTALS or SETTINGS")
	}
	body, contentType, err := clickHouseBody(statement, out.args)
	if err != nil {
		return nil, err
	}
	endpoint := b.endpoint
	endpoint.RawQuery = url.Values{
		"database":       {b.database},
		"readonly":       {"1"},
		"default_format": {"JSONCompactEachRowWithNamesAndTypes"},
	}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), body)
	if err != nil {
		return nil, errClickHouseURL
	}
	req.SetBasicAuth(b.username, b.password)
	req.Header.Set("Content-Type", contentType)
	resp, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errcode.Classify(err, errcode.ConnectionFailed).New("ClickHouse HTTP request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-ClickHouse-Exception-Code") != "" {
		// The response body and status text may contain SQL, data or credentials.
		code := errcode.Failed
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			code = errcode.PermissionDenied
		case http.StatusRequestTimeout, http.StatusGatewayTimeout:
			code = errcode.Timeout
		case http.StatusBadRequest:
			code = errcode.InvalidInput
		}
		// ClickHouse also returns permission and timeout errors as HTTP 500.
		// Classify only known server codes, never arbitrary header text.
		switch resp.Header.Get("X-ClickHouse-Exception-Code") {
		case "164", "497", "516": // READONLY, ACCESS_DENIED, AUTHENTICATION_FAILED
			code = errcode.PermissionDenied
		case "159", "209": // TIMEOUT_EXCEEDED, SOCKET_TIMEOUT
			code = errcode.Timeout
		case "394": // QUERY_WAS_CANCELLED
			code = errcode.Cancelled
		}
		return nil, code.New(fmt.Sprintf("ClickHouse request failed (HTTP %d)", resp.StatusCode))
	}
	return scanClickHouse(ctx, resp.Body, out)
}

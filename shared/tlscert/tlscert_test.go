package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
)

// pinFixtures are the metrics_data documents both readers must agree on
// (TestSQLExprMatchesExtract). want names the envelope Extract should pick:
// "" means no certificate.
var pinFixtures = []struct {
	name string
	raw  string
	want string
}{
	{name: "http only", raw: `{"http":{"final_url":"https://a.example","tls":{"not_after":"2027-01-01T00:00:00Z","days_until_expiry":30}}}`, want: "http"},
	{name: "sip only", raw: `{"sip":{"method":"OPTIONS","tls":{"not_after":"2027-02-01T00:00:00Z","days_until_expiry":60,"server_name":"sbc.example.com"}}}`, want: "sip"},
	{name: "both prefers http", raw: `{"http":{"tls":{"not_after":"2027-01-01T00:00:00Z","days_until_expiry":30}},"sip":{"tls":{"not_after":"2027-02-01T00:00:00Z","days_until_expiry":60}}}`, want: "http"},
	{name: "neither", raw: `{"sip":{"method":"OPTIONS","transport":"udp"}}`},
	{name: "http without tls falls through to sip", raw: `{"http":{"final_url":"http://a.example"},"sip":{"tls":{"days_until_expiry":5}}}`, want: "sip"},
	{name: "json null is absent", raw: `{"http":{"tls":null},"sip":{"tls":{"days_until_expiry":7}}}`, want: "sip"},
	{name: "string is absent", raw: `{"http":{"tls":"expired"}}`},
	{name: "array is absent", raw: `{"sip":{"tls":[1,2]}}`},
	{name: "envelope is a string", raw: `{"http":"tls"}`},
	{name: "envelope is an array", raw: `{"http":[{"tls":{}}],"sip":{"tls":{"days_until_expiry":1}}}`, want: "sip"},
	{name: "empty tls object counts", raw: `{"http":{"tls":{}}}`, want: "http"},
	{name: "top-level array", raw: `[{"http":{"tls":{}}}]`},
	{name: "top-level scalar", raw: `42`},
	{name: "top-level null", raw: `null`},
	{name: "empty object", raw: `{}`},
	{name: "tcp only", raw: `{"tcp":{"host":"mail.example.com","port":465,"use_tls":true,"tls":{"not_after":"2027-03-01T00:00:00Z","days_until_expiry":90,"chain_not_after":"2026-12-01T00:00:00Z","chain_min_days":20,"chain_expiring_subject":"CN=Test R3"}}}`, want: "tcp"},
	{name: "unrelated envelope", raw: `{"dns":{"tls":{"days_until_expiry":3}}}`},
	{name: "grpc only", raw: `{"grpc":{"use_tls":true,"tls":{"not_after":"2027-04-01T00:00:00Z","fingerprint_sha256":"aa"}}}`, want: "grpc"},
	{name: "websocket only", raw: `{"websocket":{"tls_version":"TLS 1.3","tls":{"days_until_expiry":3}}}`, want: "websocket"},
	{name: "postgres only", raw: `{"postgres":{"server_version":"16.4","tls":{"days_until_expiry":4}}}`, want: "postgres"},
	{name: "mysql only", raw: `{"mysql":{"tls":{"days_until_expiry":5}}}`, want: "mysql"},
	{name: "mongodb only", raw: `{"mongodb":{"role":"primary","tls":{"days_until_expiry":6}}}`, want: "mongodb"},
	{name: "rabbitmq only", raw: `{"rabbitmq":{"product":"RabbitMQ","tls":{"days_until_expiry":7}}}`, want: "rabbitmq"},
	{name: "smtp only", raw: `{"smtp":{"host":"mx.example.com","port":587,"security":"starttls","tls":{"not_after":"2027-04-01T00:00:00Z","days_until_expiry":120}}}`, want: "smtp"},
	{name: "imap only", raw: `{"imap":{"host":"imap.example.com","port":993,"security":"tls","tls":{"not_after":"2027-05-01T00:00:00Z","days_until_expiry":150}}}`, want: "imap"},
	{name: "pop3 only", raw: `{"pop3":{"host":"pop.example.com","port":995,"security":"tls","tls":{"not_after":"2027-06-01T00:00:00Z","days_until_expiry":180}}}`, want: "pop3"},
	{name: "mail without tls", raw: `{"smtp":{"host":"mx.example.com","port":25,"security":"none"}}`},
	{name: "mssql only", raw: `{"mssql":{"server_version":"Microsoft SQL Server 2022","tls":{"not_after":"2027-07-01T00:00:00Z","days_until_expiry":200}}}`, want: "mssql"},
	{name: "redis only", raw: `{"redis":{"role":"master","tls":{"days_until_expiry":8}}}`, want: "redis"},
}

// TestMetricsPathsPinned names every path in order. A new TLS-capable type
// appends its path here and in MetricsPaths together; the inventory, the
// alerter, the status page and AI evidence all follow it.
func TestMetricsPathsPinned(t *testing.T) {
	want := []string{"http.tls", "sip.tls", "tcp.tls", "grpc.tls", "websocket.tls", "postgres.tls", "mysql.tls",
		"mongodb.tls", "rabbitmq.tls", "smtp.tls", "imap.tls", "pop3.tls", "mssql.tls", "redis.tls"}
	var got []string
	for _, path := range MetricsPaths {
		got = append(got, strings.Join(path, "."))
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("MetricsPaths = %v, want %v", got, want)
	}
}

// Only a type that records a certificate can alert on it; adding a type to
// ExpiryAlertTypes is a product decision, so the set is spelled out.
func TestExpiryAlertTypesAreCertificateTypes(t *testing.T) {
	for _, typ := range ExpiryAlertTypes {
		if !RecordsCertificate(typ) {
			t.Errorf("ExpiryAlertTypes has %q, which is not in Types() %v", typ, Types())
		}
		if !AlertsOnExpiry(typ) {
			t.Errorf("AlertsOnExpiry(%q) = false", typ)
		}
	}
	if got, want := strings.Join(ExpiryAlertTypes, ","), "http,sip,tcp,smtp,imap,pop3"; got != want {
		t.Fatalf("ExpiryAlertTypes = %s, want %s", got, want)
	}
	if AlertsOnExpiry("mysql") || AlertsOnExpiry("redis") || !RecordsCertificate("redis") || RecordsCertificate("dns") {
		t.Fatal("mysql and redis record a certificate but must not alert; dns records none")
	}
}

// The fingerprint is the hex SHA-256 of the leaf's DER, the value openssl
// x509 -fingerprint -sha256 prints (without colons, lower case).
func TestFromConnectionStateFingerprint(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	cert := selfSignedCert(t, now.Add(-time.Hour), now.Add(10*24*time.Hour))
	other := selfSignedCert(t, now.Add(-time.Hour), now.Add(10*24*time.Hour))

	info := FromConnectionState(tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}, "", now)
	sum := sha256.Sum256(cert.Raw)
	if want := hex.EncodeToString(sum[:]); info.FingerprintSHA256 != want {
		t.Fatalf("fingerprint_sha256 = %q, want %q", info.FingerprintSHA256, want)
	}
	if len(info.FingerprintSHA256) != 64 || strings.ToLower(info.FingerprintSHA256) != info.FingerprintSHA256 {
		t.Fatalf("fingerprint_sha256 %q is not 64 lowercase hex characters", info.FingerprintSHA256)
	}
	// Same subject, serial and validity, another key: another identity.
	if again := FromConnectionState(tls.ConnectionState{PeerCertificates: []*x509.Certificate{other}}, "", now); again.FingerprintSHA256 == info.FingerprintSHA256 {
		t.Fatal("two different certificates share a fingerprint")
	}
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"fingerprint_sha256":"`+info.FingerprintSHA256+`"`) {
		t.Fatalf("marshalled Info lacks fingerprint_sha256: %s", raw)
	}
}

// expiryFixtures are certificate objects both Expiry readers must agree on
// (TestExpiry, TestExpirySQLMatchesExpiry).
var expiryFixtures = []struct {
	name     string
	cert     string
	notAfter string
	days     string
	subject  string
}{
	{"chain earlier than leaf", `{"subject":"CN=svc","not_after":"2027-03-01T00:00:00Z","days_until_expiry":90,"chain_not_after":"2026-12-01T00:00:00Z","chain_min_days":20,"chain_expiring_subject":"CN=Test R3"}`, "2026-12-01T00:00:00Z", "20", "CN=Test R3"},
	{"leaf is the earliest", `{"subject":"CN=svc","not_after":"2027-03-01T00:00:00Z","days_until_expiry":90,"chain_not_after":"2027-03-01T00:00:00Z","chain_min_days":90,"chain_expiring_subject":"CN=svc"}`, "2027-03-01T00:00:00Z", "90", "CN=svc"},
	{"snapshot before chain capture", `{"subject":"CN=svc","not_after":"2027-03-01T00:00:00Z","days_until_expiry":90}`, "2027-03-01T00:00:00Z", "90", "CN=svc"},
	{"empty chain_not_after falls back", `{"subject":"CN=svc","not_after":"2027-03-01T00:00:00Z","days_until_expiry":90,"chain_not_after":"","chain_min_days":1,"chain_expiring_subject":"CN=x"}`, "2027-03-01T00:00:00Z", "90", "CN=svc"},
	{"null chain_not_after falls back", `{"not_after":"2027-03-01T00:00:00Z","chain_not_after":null}`, "2027-03-01T00:00:00Z", "", ""},
	{"chain without days", `{"not_after":"2027-03-01T00:00:00Z","days_until_expiry":90,"chain_not_after":"2026-12-01T00:00:00Z"}`, "2026-12-01T00:00:00Z", "", ""},
	{"nothing", `{}`, "", "", ""},
}

func TestExpiry(t *testing.T) {
	for _, tt := range expiryFixtures {
		t.Run(tt.name, func(t *testing.T) {
			var info Info
			if err := json.Unmarshal([]byte(tt.cert), &info); err != nil {
				t.Fatal(err)
			}
			notAfter, days, subject := info.Expiry()
			gotDays := ""
			if days != nil {
				gotDays = jsonNumber(*days)
			}
			if notAfter != tt.notAfter || gotDays != tt.days || subject != tt.subject {
				t.Errorf("Expiry() = %q, %q, %q; want %q, %q, %q", notAfter, gotDays, subject, tt.notAfter, tt.days, tt.subject)
			}
		})
	}
}

func jsonNumber(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

// testCA issues certificates for chain tests.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newCert(t *testing.T, cn string, notAfter time.Time, parent *testCA, isCA bool) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
	}
	if isCA {
		tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature
	} else {
		tmpl.DNSNames = []string{cn}
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	signer, signerKey := tmpl, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert: cert, key: key}
}

func TestFromConnectionStateChainExpiry(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	root := newCert(t, "Test Root", now.Add(30*day), nil, true) // expires first, but is the trust anchor
	inter := newCert(t, "Test Intermediate", now.Add(40*day), root, true)
	leaf := newCert(t, "svc.example.com", now.Add(300*day), inter, false)

	roots := x509.NewCertPool()
	roots.AddCert(root.cert)
	inters := x509.NewCertPool()
	inters.AddCert(inter.cert)
	chains, err := leaf.cert.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inters, DNSName: "svc.example.com", CurrentTime: now})
	if err != nil {
		t.Fatal(err)
	}

	for name, cs := range map[string]tls.ConnectionState{
		"verified chain":             {PeerCertificates: []*x509.Certificate{leaf.cert, inter.cert}, VerifiedChains: chains},
		"verified, root sent too":    {PeerCertificates: []*x509.Certificate{leaf.cert, inter.cert, root.cert}, VerifiedChains: chains},
		"skip-verify, root sent too": {PeerCertificates: []*x509.Certificate{leaf.cert, inter.cert, root.cert}},
	} {
		t.Run(name, func(t *testing.T) {
			info := FromConnectionState(cs, "svc.example.com", now)
			if want := now.Add(40 * day).Format(time.RFC3339); info.ChainNotAfter != want {
				t.Fatalf("chain_not_after = %s, want the intermediate's %s (never the root's)", info.ChainNotAfter, want)
			}
			if info.ChainMinDays == nil || *info.ChainMinDays != 40 {
				t.Fatalf("chain_min_days = %v, want 40", info.ChainMinDays)
			}
			if info.ChainExpiringSubject != "CN=Test Intermediate" {
				t.Fatalf("chain_expiring_subject = %q", info.ChainExpiringSubject)
			}
			if *info.DaysUntilExpiry != 300 {
				t.Fatalf("leaf days = %d, want 300", *info.DaysUntilExpiry)
			}
			if notAfter, days, subject := info.Expiry(); notAfter != info.ChainNotAfter || *days != 40 || subject != "CN=Test Intermediate" {
				t.Fatalf("Expiry() = %s %d %s", notAfter, *days, subject)
			}
		})
	}

	// The leaf expiring first is the chain's expiry too; a self-signed leaf
	// is kept, and so is a leaf the trust store holds itself.
	self := selfSignedCert(t, now.Add(-time.Hour), now.Add(10*day))
	for name, cs := range map[string]tls.ConnectionState{
		"unverified": {PeerCertificates: []*x509.Certificate{self}},
		"trusted":    {PeerCertificates: []*x509.Certificate{self}, VerifiedChains: [][]*x509.Certificate{{self}}},
	} {
		info := FromConnectionState(cs, "", now)
		if info.ChainNotAfter != info.NotAfter || *info.ChainMinDays != 10 || info.ChainExpiringSubject != info.Subject {
			t.Fatalf("%s self-signed leaf: chain_not_after %s (leaf %s), days %d, subject %q", name, info.ChainNotAfter, info.NotAfter, *info.ChainMinDays, info.ChainExpiringSubject)
		}
	}
}

func TestExtractFixtures(t *testing.T) {
	for _, tt := range pinFixtures {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractRaw(json.RawMessage(tt.raw))
			if tt.want == "" {
				if got != nil {
					t.Fatalf("ExtractRaw = %s, want nil", got)
				}
				if Extract(json.RawMessage(tt.raw)) != nil {
					t.Fatal("Extract != nil, want nil")
				}
				return
			}
			var doc map[string]json.RawMessage
			var envelope map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tt.raw), &doc); err != nil {
				t.Fatalf("fixture: %v", err)
			}
			if err := json.Unmarshal(doc[tt.want], &envelope); err != nil {
				t.Fatalf("fixture %s envelope: %v", tt.want, err)
			}
			if !jsonEqual(t, got, envelope["tls"]) {
				t.Fatalf("ExtractRaw = %s, want %s.tls = %s", got, tt.want, envelope["tls"])
			}
		})
	}
}

// ExtractTop is Extract after one top-level parse: same answer on every
// pin fixture.
func TestExtractTopMatchesExtract(t *testing.T) {
	for _, tt := range pinFixtures {
		want := Extract(json.RawMessage(tt.raw))
		got := ExtractTop(TopLevel(json.RawMessage(tt.raw)))
		if (want == nil) != (got == nil) || (want != nil && !reflect.DeepEqual(*want, *got)) {
			t.Errorf("%s: ExtractTop = %+v, Extract = %+v", tt.name, got, want)
		}
	}
	for _, raw := range []string{"", "null", "[]", "{", `"x"`} {
		if TopLevel(json.RawMessage(raw)) != nil || ExtractTop(TopLevel(json.RawMessage(raw))) != nil {
			t.Errorf("TopLevel(%q) != nil", raw)
		}
	}
	if got := Types(); len(got) != len(MetricsPaths) || got[0] != "http" || got[len(got)-1] != "redis" {
		t.Errorf("Types() = %v", got)
	}
}

func TestExtractDecodes(t *testing.T) {
	info := Extract(json.RawMessage(`{"sip":{"tls":{"not_after":"2027-02-01T00:00:00Z","days_until_expiry":60,"server_name":"sbc.example.com"}}}`))
	if info == nil || info.NotAfter != "2027-02-01T00:00:00Z" || info.DaysUntilExpiry == nil || *info.DaysUntilExpiry != 60 || info.ServerName != "sbc.example.com" {
		t.Fatalf("Extract = %+v", info)
	}
	for _, raw := range []string{"", "   ", "not json", `{"http":{"tls":{"days_until_expiry":"soon"}}}`} {
		if got := Extract(json.RawMessage(raw)); got != nil {
			t.Errorf("Extract(%q) = %+v, want nil", raw, got)
		}
	}
}

func TestSQLExprCoversEveryPath(t *testing.T) {
	expr := SQLExpr("cr.metrics_data")
	if !strings.HasPrefix(expr, "COALESCE(") {
		t.Fatalf("SQLExpr = %s", expr)
	}
	for _, path := range MetricsPaths {
		if !strings.Contains(expr, "cr.metrics_data #> '{"+strings.Join(path, ",")+"}'") {
			t.Errorf("SQLExpr misses path %v: %s", path, expr)
		}
	}
}

func TestFromConnectionState(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	cert := selfSignedCert(t, now.Add(-time.Hour), now.Add(10*24*time.Hour))

	if FromConnectionState(tls.ConnectionState{}, "sbc.example.com", now) != nil {
		t.Fatal("no peer certificate must give nil")
	}

	info := FromConnectionState(tls.ConnectionState{
		Version:          tls.VersionTLS13,
		CipherSuite:      tls.TLS_AES_128_GCM_SHA256,
		PeerCertificates: []*x509.Certificate{cert},
	}, "sbc.example.com", now)
	if info == nil {
		t.Fatal("FromConnectionState = nil")
	}
	if info.DaysUntilExpiry == nil || *info.DaysUntilExpiry != 10 {
		t.Fatalf("days_until_expiry = %v, want 10", info.DaysUntilExpiry)
	}
	if info.Version != "TLS 1.3" || info.CipherSuite != "TLS_AES_128_GCM_SHA256" || info.ServerName != "sbc.example.com" {
		t.Fatalf("session fields = %+v", info)
	}
	if info.NotAfter != now.Add(10*24*time.Hour).Format(time.RFC3339) || info.NotBefore != now.Add(-time.Hour).Format(time.RFC3339) {
		t.Fatalf("validity = %s .. %s", info.NotBefore, info.NotAfter)
	}
	if len(info.DNSNames) != 1 || info.DNSNames[0] != "sbc.example.com" || len(info.IPAddresses) != 1 || info.IPAddresses[0] != "192.0.2.10" {
		t.Fatalf("names = %v %v", info.DNSNames, info.IPAddresses)
	}
	if info.PeerCertificates != 1 || info.VerifiedChains != 0 {
		t.Fatalf("counts = %d peer, %d chains", info.PeerCertificates, info.VerifiedChains)
	}

	// Truncation toward zero: 9 days 23 hours left reports 9.
	info = FromConnectionState(tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}, "", now.Add(time.Hour))
	if *info.DaysUntilExpiry != 9 {
		t.Fatalf("days_until_expiry an hour later = %d, want 9", *info.DaysUntilExpiry)
	}

	// The JSON keys are the stored contract shared with http.tls.
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"not_after"`, `"not_before"`, `"days_until_expiry"`, `"subject"`, `"issuer"`, `"serial_number"`, `"dns_names"`, `"ip_addresses"`, `"peer_certificates"`, `"chain_not_after"`, `"chain_min_days"`, `"chain_expiring_subject"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("marshalled Info lacks %s: %s", key, raw)
		}
	}
}

func selfSignedCert(t *testing.T, notBefore, notAfter time.Time) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "sbc.example.com"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		DNSNames:     []string{"sbc.example.com"},
		IPAddresses:  []net.IP{net.ParseIP("192.0.2.10")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var va, vb interface{}
	if err := json.Unmarshal(a, &va); err != nil {
		t.Fatalf("decode %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &vb); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	ra, _ := json.Marshal(va)
	rb, _ := json.Marshal(vb)
	return string(ra) == string(rb)
}

// crossSign issues a certificate with subject's name and key, signed by
// signer: a root cross-signed by an older root.
func crossSign(t *testing.T, subject, signer *testCA, notAfter time.Time) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               subject.cert.Subject,
		NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer.cert, &subject.key.PublicKey, signer.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// Without a verified chain (tls_skip_verify) the chain is the issuer path
// from the leaf, not every presented certificate: a stale cross-signed root
// the server still sends (ISRG Root X1 by the expired DST Root CA X3) must
// not drive chain_min_days negative, and neither may an unrelated extra.
func TestFromConnectionStateUnverifiedChainWalksIssuerPath(t *testing.T) {
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	oldRoot := newCert(t, "Old Root", now.Add(-20*day), nil, true)
	root := newCert(t, "Test Root X1", now.Add(3000*day), nil, true)
	expiredCross := crossSign(t, root, oldRoot, now.Add(-16*day))
	validCross := crossSign(t, root, oldRoot, now.Add(25*day))
	inter := newCert(t, "Test R3", now.Add(60*day), root, true)
	leaf := newCert(t, "svc.example.com", now.Add(80*day), inter, false)
	stray := newCert(t, "Unrelated CA", now.Add(-5*day), nil, true)
	strayInter := newCert(t, "Stray Intermediate", now.Add(-3*day), stray, true)

	trusted := x509.NewCertPool()
	trusted.AddCert(root.cert)
	noRoots := func() *x509.CertPool { return x509.NewCertPool() }
	withRoot := func() *x509.CertPool { return trusted }
	defer func(orig func() *x509.CertPool) { trustedRoots = orig }(trustedRoots)

	tests := []struct {
		name        string
		presented   []*x509.Certificate
		roots       func() *x509.CertPool
		wantSubject string
		wantDays    int
	}{
		{"expired cross-sign of a trusted root is skipped", []*x509.Certificate{leaf.cert, inter.cert, expiredCross}, withRoot, "CN=Test R3", 60},
		{"expired cross-sign of a presented root is skipped", []*x509.Certificate{leaf.cert, inter.cert, expiredCross, root.cert}, noRoots, "CN=Test R3", 60},
		{"unrelated presented certificates are ignored", []*x509.Certificate{leaf.cert, strayInter.cert, inter.cert, stray.cert}, noRoots, "CN=Test R3", 60},
		{"an unexpired cross-sign is on the path", []*x509.Certificate{leaf.cert, inter.cert, validCross}, withRoot, "CN=Test Root X1", 25},
		{"the walk stops at an issuer not presented", []*x509.Certificate{leaf.cert}, noRoots, "CN=svc.example.com", 80},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			trustedRoots = tt.roots
			info := FromConnectionState(tls.ConnectionState{PeerCertificates: tt.presented}, "svc.example.com", now)
			if info.ChainExpiringSubject != tt.wantSubject {
				t.Fatalf("chain_expiring_subject = %q, want %q", info.ChainExpiringSubject, tt.wantSubject)
			}
			if info.ChainMinDays == nil || *info.ChainMinDays != tt.wantDays {
				t.Fatalf("chain_min_days = %v, want %d", info.ChainMinDays, tt.wantDays)
			}
		})
	}
}

func TestExpirySQLShape(t *testing.T) {
	notAfter, days, subject := ExpirySQL("c.tls")
	for _, expr := range []string{notAfter, days, subject} {
		if !strings.Contains(expr, "c.tls ->> 'chain_not_after'") {
			t.Errorf("ExpirySQL expression does not branch on chain_not_after: %s", expr)
		}
	}
}

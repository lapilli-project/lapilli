package cloud

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"golang.org/x/oauth2"

	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/prom"
)

// guarded sets a guard that refuses every request, and gives the hosts
// it was asked for.
func guarded(t *testing.T) func() []string {
	var mu sync.Mutex
	var hosts []string
	release := egress.Guard(func(r *http.Request) error {
		mu.Lock()
		hosts = append(hosts, r.Method+" "+r.URL.Host)
		mu.Unlock()
		return errors.New("refused by the test's guard")
	})
	t.Cleanup(release)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), hosts...)
	}
}

func asked(hosts []string, host string) bool {
	for _, h := range hosts {
		if strings.HasSuffix(h, " "+host) {
			return true
		}
	}
	return false
}

// While a guard is set, Google's token source asks through it: for the
// history (Auth) and for a cloud's alarms (Request).
func TestGoogleThroughGuard(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	sa, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "example", "private_key_id": "k1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "client_email": "lapilli@example.iam.gserviceaccount.com",
		"client_id": "1", "token_uri": "https://oauth2.example.invalid/token"})
	file := filepath.Join(t.TempDir(), "sa.json")
	os.WriteFile(file, sa, 0o600)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", file)
	seen := guarded(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sign, err := Request(ctx, "google", "https://monitoring.googleapis.com/v3/projects/example/alertPolicies", "")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "https://monitoring.googleapis.com/v3/projects/example/alertPolicies", nil)
	if err := sign(req); err == nil || !asked(seen(), "oauth2.example.invalid") {
		t.Errorf("alarms: %v; the guard saw %v", err, seen())
	}
	opt, err := Auth(ctx, "google", "https://monitoring.googleapis.com/v1/projects/example/location/global/prometheus", "")
	if err != nil {
		t.Fatal(err)
	}
	before := len(seen())
	c := prom.New("https://monitoring.googleapis.com/v1/projects/example/location/global/prometheus", "test", opt)
	c.QueryRange(ctx, "vector(1)", time.Now(), time.Now(), time.Minute)
	if got := seen()[before:]; !asked(got, "oauth2.example.invalid") {
		t.Errorf("history: the guard saw %v", got)
	}
}

// While a guard is set, Azure's credentials ask through it: the default
// credential, and a user-assigned identity's. Azure's pipeline asks again
// after a refusal, a while apart: the first is enough.
func TestAzureThroughGuard(t *testing.T) {
	t.Setenv("AZURE_TOKEN_CREDENTIALS", "EnvironmentCredential")
	t.Setenv("AZURE_TENANT_ID", "00000000-0000-0000-0000-000000000001")
	t.Setenv("AZURE_CLIENT_ID", "00000000-0000-0000-0000-000000000002")
	t.Setenv("AZURE_CLIENT_SECRET", "example-secret")
	t.Setenv("AZURE_AUTHORITY_HOST", "https://login.example.invalid/")
	seen := guarded(t)
	signed := func(as string) ([]string, error) {
		before := len(seen())
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sign, err := Request(ctx, "azure", "https://management.azure.com/subscriptions/x", as)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://management.azure.com/subscriptions/x", nil)
		err = sign(req)
		return seen()[before:], err
	}
	if got, err := signed(""); err == nil || len(got) == 0 {
		t.Errorf("the default credential: %v; the guard saw %v", err, got)
	}
	token := filepath.Join(t.TempDir(), "token")
	os.WriteFile(token, []byte("example.federated.token"), 0o600)
	t.Setenv("AZURE_FEDERATED_TOKEN_FILE", token)
	if got, err := signed("00000000-0000-0000-0000-000000000003"); err == nil || len(got) == 0 {
		t.Errorf("a user-assigned identity: %v; the guard saw %v", err, got)
	}
}

// With --ca-file's bundle trusted, the SDKs ask with egress's client.
func TestTrustedClient(t *testing.T) {
	s := httptest.NewTLSServer(http.NotFoundHandler())
	defer s.Close()
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	if azureDefault() != nil {
		t.Fatal("a client of egress with no guard and no bundle")
	}
	if err := egress.Trust(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})); err != nil {
		t.Fatal(err)
	}
	if azureDefault() == nil || azureClient().Transport == nil || googleContext(context.Background()).Value(oauth2.HTTPClient) == nil {
		t.Error("the SDKs ask with clients of their own")
	}
}

// With --ca-file's bundle trusted, AWS's configuration loads, its client
// trusting that bundle and one of AWS's own (ca_bundle) beside it.
func TestTrustedAWS(t *testing.T) {
	before := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = before })
	ours, theirs := privateServer(t), privateServer(t)
	dir := t.TempDir()
	bundle, conf := filepath.Join(dir, "aws.pem"), filepath.Join(dir, "config")
	if err := errors.Join(os.WriteFile(bundle, pemOf(theirs), 0o600),
		os.WriteFile(conf, []byte("[default]\nca_bundle = "+bundle+"\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"AWS_CA_BUNDLE", "AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		t.Setenv(env, "")
	}
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "none"))
	if err := egress.Trust(pemOf(ours)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, conf string
		theirs     bool
	}{{"with ca_bundle", conf, true}, {"without", filepath.Join(dir, "none"), false}} {
		t.Setenv("AWS_CONFIG_FILE", c.conf)
		cfg, err := config.LoadDefaultConfig(context.Background(), awsOptions("eu-west-1")...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for s, want := range map[*httptest.Server]bool{ours: true, theirs: c.theirs} {
			req, _ := http.NewRequest(http.MethodGet, s.URL, nil)
			resp, err := cfg.HTTPClient.Do(req)
			if err == nil {
				resp.Body.Close()
			}
			if (err == nil) != want {
				t.Errorf("%s: asked %v, want trusted %v", c.name, err, want)
			}
		}
	}
}

// privateServer is a TLS server whose certificate it signed itself.
func privateServer(t *testing.T) *httptest.Server {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	c := &x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "ca " + n.String()}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(http.NotFoundHandler())
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func pemOf(s *httptest.Server) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.TLS.Certificates[0].Certificate[0]})
}

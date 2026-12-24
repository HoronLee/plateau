package data

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/security/safehttp"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

const (
	tektonResultsTimeout        = 8 * time.Second
	maxTektonResultsBodyBytes   = 16 << 20 // 16 MiB
	defaultSATokenPath          = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	tektonResultsPipelineFilter = `data_type == "tekton.dev/v1.PipelineRun" || data_type == "tekton.dev/v1beta1.PipelineRun"`
)

// TektonResultsClient queries archived Tekton PipelineRuns over the Tekton Results v1alpha2 REST API.
type TektonResultsClient struct {
	data          *Data
	baseURL       string
	tlsSecretNS   string
	tlsSecretName string
	caPath        string

	mu         sync.Mutex
	httpClient *http.Client
	certLoaded time.Time
}

type tektonResultsListRecordsResponse struct {
	Records            []tektonResultsRecord `json:"records"`
	NextPageToken      string                `json:"nextPageToken"`
	NextPageTokenSnake string                `json:"next_page_token"`
}

type tektonResultsRecord struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
	Data struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"data"`
}

// NewTektonResultsClient constructs the read-only Tekton Results REST client.
func NewTektonResultsClient(d *Data) (*TektonResultsClient, error) {
	if d == nil {
		return nil, fmt.Errorf("devops tekton results client: data is nil")
	}
	return &TektonResultsClient{
		data:          d,
		baseURL:       strings.TrimRight(strings.TrimSpace(d.cfg.GetTektonResultsUrl()), "/"),
		tlsSecretNS:   strings.TrimSpace(d.cfg.GetTektonResultsTlsSecretNamespace()),
		tlsSecretName: strings.TrimSpace(d.cfg.GetTektonResultsTlsSecretName()),
		caPath:        strings.TrimSpace(d.cfg.GetTektonResultsCaPath()),
	}, nil
}

// ListPipelineRuns returns archived PipelineRun unstructured snapshots stored in Tekton Results for namespace.
// When tekton_results_url is unconfigured it returns an empty slice with degraded=false.
// When the Results API is unreachable or fails, it logs a warning and returns degraded=true.
func (c *TektonResultsClient) ListPipelineRuns(ctx context.Context, namespace string) ([]unstructured.Unstructured, bool) {
	if c == nil || c.baseURL == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, tektonResultsTimeout)
	defer cancel()
	items, err := c.listPipelineRunsStrict(ctx, namespace)
	if err != nil {
		c.data.log.Warn("tekton results list pipeline runs degraded",
			"namespace", namespace,
			"error", err,
		)
		return nil, true
	}
	return items, false
}

// GetPipelineRun fetches one archived PipelineRun by immutable Kubernetes UID.
func (c *TektonResultsClient) GetPipelineRun(ctx context.Context, namespace, uid string) (*unstructured.Unstructured, error) {
	if c == nil || c.baseURL == "" {
		return nil, biz.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, tektonResultsTimeout)
	defer cancel()
	client, err := c.getHTTPClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	token := c.readBearerToken()

	// Fast path: Tekton Results normally stores the PipelineRun record at parents/{ns}/results/{uid}/records/{uid}.
	directURL := fmt.Sprintf(
		"%s/apis/results.tekton.dev/v1alpha2/parents/%s/results/%s/records/%s",
		c.baseURL,
		url.PathEscape(namespace),
		url.PathEscape(uid),
		url.PathEscape(uid),
	)
	var rec tektonResultsRecord
	if err := c.doJSON(ctx, client, directURL, token, &rec); err == nil {
		if obj, decErr := decodeTektonResultsRecord(rec); decErr == nil && string(obj.GetUID()) == uid {
			return obj, nil
		}
	} else if !errors.Is(err, biz.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}

	// Fallback: scan archived PipelineRuns for the namespace in case result/record UIDs differ.
	items, err := c.listPipelineRunsStrict(ctx, namespace)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	for i := range items {
		if string(items[i].GetUID()) == uid {
			found := items[i]
			return &found, nil
		}
	}
	return nil, biz.ErrNotFound
}

func (c *TektonResultsClient) listPipelineRunsStrict(ctx context.Context, namespace string) ([]unstructured.Unstructured, error) {
	client, err := c.getHTTPClient(ctx)
	if err != nil {
		return nil, err
	}
	token := c.readBearerToken()

	endpoint := fmt.Sprintf("%s/apis/results.tekton.dev/v1alpha2/parents/%s/results/-/records", c.baseURL, url.PathEscape(namespace))
	params := url.Values{}
	params.Set("filter", tektonResultsPipelineFilter)
	params.Set("order_by", "create_time desc")
	params.Set("page_size", "200")
	seenTokens := make(map[string]struct{})
	var out []unstructured.Unstructured
	for {
		var resp tektonResultsListRecordsResponse
		if err := c.doJSON(ctx, client, endpoint+"?"+params.Encode(), token, &resp); err != nil {
			if len(seenTokens) == 0 && errors.Is(err, biz.ErrNotFound) {
				return nil, nil
			}
			return nil, err
		}

		for _, rec := range resp.Records {
			obj, decErr := decodeTektonResultsRecord(rec)
			if decErr != nil {
				continue
			}
			out = append(out, *obj)
		}

		next := strings.TrimSpace(resp.NextPageToken)
		if next == "" {
			next = strings.TrimSpace(resp.NextPageTokenSnake)
		}
		if next == "" {
			return out, nil
		}
		if _, seen := seenTokens[next]; seen {
			return nil, errors.New("tekton results returned a repeated page token")
		}
		seenTokens[next] = struct{}{}
		params.Set("page_token", next)
	}
}

func (c *TektonResultsClient) doJSON(ctx context.Context, client *http.Client, endpoint, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build tekton results request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := safehttp.ReadBounded(resp.Body, maxTektonResultsBodyBytes)
	if readErr != nil {
		return fmt.Errorf("read tekton results response: %w", readErr)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if len(body) == 0 {
			return nil
		}
		return json.Unmarshal(body, out)
	case resp.StatusCode == http.StatusNotFound:
		return biz.ErrNotFound
	default:
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("tekton results returned HTTP %d: %s", resp.StatusCode, msg)
	}
}

func (c *TektonResultsClient) getHTTPClient(ctx context.Context) (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.httpClient != nil && time.Since(c.certLoaded) < 5*time.Minute {
		return c.httpClient, nil
	}

	rootCAs, err := x509.SystemCertPool()
	if err != nil || rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}

	pemBytes, err := c.loadTLSCA(ctx)
	if err != nil {
		return nil, err
	}
	if len(pemBytes) > 0 {
		if !rootCAs.AppendCertsFromPEM(pemBytes) {
			return nil, fmt.Errorf("failed to parse Tekton Results TLS certificate PEM")
		}
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    rootCAs,
	}
	c.httpClient = &http.Client{
		Timeout:   tektonResultsTimeout,
		Transport: transport,
	}
	c.certLoaded = time.Now()
	return c.httpClient, nil
}

func (c *TektonResultsClient) loadTLSCA(ctx context.Context) ([]byte, error) {
	if c.caPath != "" {
		b, err := os.ReadFile(c.caPath)
		if err != nil {
			return nil, fmt.Errorf("read tekton_results_ca_path %q: %w", c.caPath, err)
		}
		return b, nil
	}
	if c.tlsSecretNS == "" || c.tlsSecretName == "" || c.data == nil || c.data.client == nil {
		return nil, nil
	}

	var sec corev1.Secret
	if err := c.data.client.Get(ctx, types.NamespacedName{Namespace: c.tlsSecretNS, Name: c.tlsSecretName}, &sec); err != nil {
		return nil, fmt.Errorf("read Tekton Results TLS Secret %s/%s: %w", c.tlsSecretNS, c.tlsSecretName, err)
	}
	var merged []byte
	if ca := sec.Data["ca.crt"]; len(ca) > 0 {
		merged = append(merged, ca...)
		merged = append(merged, '\n')
	}
	if cert := sec.Data["tls.crt"]; len(cert) > 0 {
		merged = append(merged, cert...)
		merged = append(merged, '\n')
	}
	return merged, nil
}

func (c *TektonResultsClient) readBearerToken() string {
	if c.data != nil && c.data.pool != nil {
		if rc, err := c.data.pool.RESTConfigFor(biz.DefaultControlLocation, biz.ProductDevOps); err == nil && rc != nil {
			if tok := strings.TrimSpace(rc.BearerToken); tok != "" {
				return tok
			}
			if rc.BearerTokenFile != "" {
				if raw, readErr := os.ReadFile(rc.BearerTokenFile); readErr == nil {
					if tok := strings.TrimSpace(string(raw)); tok != "" {
						return tok
					}
				}
			}
		}
	}
	if raw, err := os.ReadFile(defaultSATokenPath); err == nil {
		return strings.TrimSpace(string(raw))
	}
	return ""
}

func decodeTektonResultsRecord(rec tektonResultsRecord) (*unstructured.Unstructured, error) {
	if strings.TrimSpace(rec.Data.Value) == "" {
		return nil, fmt.Errorf("empty record payload")
	}
	rawJSON, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rec.Data.Value))
	if err != nil {
		return nil, fmt.Errorf("decode record value base64: %w", err)
	}
	obj := &unstructured.Unstructured{}
	if err := json.Unmarshal(rawJSON, &obj.Object); err != nil {
		return nil, fmt.Errorf("unmarshal archived PipelineRun json: %w", err)
	}
	if obj.GetUID() == "" && rec.UID != "" {
		obj.SetUID(types.UID(rec.UID))
	}
	return obj, nil
}

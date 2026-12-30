package data

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/HoronLee/plateau/security/safehttp"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	tektonResultsTimeout        = 8 * time.Second
	maxTektonResultsBodyBytes   = 16 << 20 // 16 MiB
	defaultSATokenPath          = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	tektonResultsPipelineFilter = `data_type == "tekton.dev/v1.PipelineRun" || data_type == "tekton.dev/v1beta1.PipelineRun"`
)

// TektonResultsClient queries archived Tekton PipelineRuns, TaskRuns, and S3 logs over the Results v1alpha2 REST API.
type TektonResultsClient struct {
	data          *Data
	baseURL       string
	tlsSecretNS   string
	tlsSecretName string
	caPath        string

	mu           sync.Mutex
	httpClient   *http.Client
	streamClient *http.Client
	certLoaded   time.Time
}

// TektonResultRecords groups decoded Tekton Results records belonging to one Result.
type TektonResultRecords struct {
	ResultUID   string
	PipelineRun *tektonv1.PipelineRun
	TaskRuns    []tektonv1.TaskRun
	LogRecords  []TektonResultLogRecord
}

// TektonResultLogRecord holds parsed metadata for a Tekton Results Log record.
type TektonResultLogRecord struct {
	Name         string
	UID          string
	ResourceUID  string
	ResourceKind string
	ResourceName string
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

type tektonResultsLogPayload struct {
	Name string `json:"name"`
	UID  string `json:"uid"`
	Spec struct {
		Resource struct {
			UID  string `json:"uid"`
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"resource"`
	} `json:"spec"`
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

// ListPipelineRuns returns archived PipelineRuns stored in Tekton Results for namespace.
// Returns (nil, false) when tekton_results_url is unconfigured, and (nil, true) on transient failure.
func (c *TektonResultsClient) ListPipelineRuns(ctx context.Context, namespace string) ([]tektonv1.PipelineRun, bool) {
	if c.baseURL == "" {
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

// GetPipelineRun fetches one archived PipelineRun by immutable Kubernetes UID or exact Kubernetes name.
func (c *TektonResultsClient) GetPipelineRun(ctx context.Context, namespace, id string) (*tektonv1.PipelineRun, error) {
	id = strings.TrimSpace(id)
	if c.baseURL == "" || id == "" {
		return nil, biz.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, tektonResultsTimeout)
	defer cancel()
	client, err := c.getHTTPClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	token := c.readBearerToken()

	// Fast path: Tekton Results normally stores the PipelineRun at parents/{ns}/results/{uid}/records/{uid}.
	directURL := fmt.Sprintf(
		"%s/apis/results.tekton.dev/v1alpha2/parents/%s/results/%s/records/%s",
		c.baseURL,
		url.PathEscape(namespace),
		url.PathEscape(id),
		url.PathEscape(id),
	)
	var rec tektonResultsRecord
	if err := c.doJSON(ctx, client, directURL, token, &rec); err == nil {
		var pr tektonv1.PipelineRun
		if decodeTektonRecord(rec, namespace, &pr) == nil && string(pr.UID) == id {
			return &pr, nil
		}
	} else if !errors.Is(err, biz.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}

	// Fallback: scan archived PipelineRuns, preferring exact UID match over newest exact Kubernetes name.
	items, err := c.listPipelineRunsStrict(ctx, namespace)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	var bestByName *tektonv1.PipelineRun
	for i := range items {
		if string(items[i].UID) == id {
			found := items[i]
			return &found, nil
		}
		if items[i].Name == id {
			if bestByName == nil || items[i].CreationTimestamp.After(bestByName.CreationTimestamp.Time) {
				candidate := items[i]
				bestByName = &candidate
			}
		}
	}
	if bestByName != nil {
		return bestByName, nil
	}
	return nil, biz.ErrNotFound
}

// The Results annotation is a lookup hint, not authority to substitute a
// different run when assembling details, artifacts or archived logs.
func (c *TektonResultsClient) recordsForRun(ctx context.Context, namespace string, pr *tektonv1.PipelineRun) (*TektonResultRecords, error) {
	records, err := c.ListResultRecords(ctx, namespace, resolveResultUID(pr))
	if err != nil {
		return nil, err
	}
	if records.PipelineRun != nil && records.PipelineRun.UID != pr.UID {
		return nil, biz.ErrConflict
	}
	return records, nil
}

// ListResultRecords loads all PipelineRun, TaskRun, and Log records belonging to one Tekton Result.
func (c *TektonResultsClient) ListResultRecords(ctx context.Context, namespace, resultUID string) (*TektonResultRecords, error) {
	if c.baseURL == "" || strings.TrimSpace(resultUID) == "" {
		return nil, biz.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, tektonResultsTimeout)
	defer cancel()
	client, err := c.getHTTPClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	token := c.readBearerToken()

	endpoint := fmt.Sprintf(
		"%s/apis/results.tekton.dev/v1alpha2/parents/%s/results/%s/records",
		c.baseURL,
		url.PathEscape(namespace),
		url.PathEscape(resultUID),
	)
	params := url.Values{"page_size": {"200"}}
	out := &TektonResultRecords{ResultUID: resultUID}

	err = c.paginateRecords(ctx, client, endpoint, params, token, func(rec tektonResultsRecord) {
		if !strings.HasPrefix(rec.Name, namespace+"/results/"+resultUID+"/records/") {
			return
		}
		dataType := strings.TrimSpace(rec.Data.Type)
		switch {
		case strings.HasSuffix(dataType, ".Log"):
			if logRec, ok := decodeTektonResultsLogRecord(rec); ok {
				out.LogRecords = append(out.LogRecords, logRec)
			}
		case strings.HasSuffix(dataType, ".TaskRun"):
			var tr tektonv1.TaskRun
			if decodeTektonRecord(rec, namespace, &tr) == nil {
				out.TaskRuns = append(out.TaskRuns, tr)
			}
		case strings.HasSuffix(dataType, ".PipelineRun"):
			var pr tektonv1.PipelineRun
			if decodeTektonRecord(rec, namespace, &pr) == nil {
				out.PipelineRun = &pr
			}
		}
	})
	if err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return nil, biz.ErrNotFound
		}
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	return out, nil
}

// OpenLogStream opens the raw archived log body from Tekton Results Logs API (backed by RustFS S3).
func (c *TektonResultsClient) OpenLogStream(ctx context.Context, namespace, resultUID, logUID string) (io.ReadCloser, error) {
	if c.baseURL == "" || strings.TrimSpace(resultUID) == "" || strings.TrimSpace(logUID) == "" {
		return nil, biz.ErrNotFound
	}
	client, err := c.getStreamClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	endpoint := fmt.Sprintf(
		"%s/apis/results.tekton.dev/v1alpha2/parents/%s/results/%s/logs/%s",
		c.baseURL,
		url.PathEscape(namespace),
		url.PathEscape(resultUID),
		url.PathEscape(logUID),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build tekton results log request: %w", err)
	}
	if token := c.readBearerToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %v", biz.ErrResultsUnavailable, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Body, nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, biz.ErrNotFound
	}
	return nil, fmt.Errorf("%w: tekton results log returned HTTP %d", biz.ErrResultsUnavailable, resp.StatusCode)
}

func (c *TektonResultsClient) listPipelineRunsStrict(ctx context.Context, namespace string) ([]tektonv1.PipelineRun, error) {
	client, err := c.getHTTPClient(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s/apis/results.tekton.dev/v1alpha2/parents/%s/results/-/records", c.baseURL, url.PathEscape(namespace))
	params := url.Values{
		"filter":    {tektonResultsPipelineFilter},
		"order_by":  {"create_time desc"},
		"page_size": {"200"},
	}

	var out []tektonv1.PipelineRun
	err = c.paginateRecords(ctx, client, endpoint, params, c.readBearerToken(), func(rec tektonResultsRecord) {
		var pr tektonv1.PipelineRun
		if decodeTektonRecord(rec, namespace, &pr) == nil {
			out = append(out, pr)
		}
	})
	if errors.Is(err, biz.ErrNotFound) {
		return nil, nil
	}
	return out, err
}

func (c *TektonResultsClient) paginateRecords(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	params url.Values,
	token string,
	visit func(tektonResultsRecord),
) error {
	seenTokens := make(map[string]struct{})
	for {
		var resp tektonResultsListRecordsResponse
		if err := c.doJSON(ctx, client, endpoint+"?"+params.Encode(), token, &resp); err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				if len(seenTokens) == 0 {
					return biz.ErrNotFound
				}
				return errors.New("tekton results continuation page returned HTTP 404")
			}
			return err
		}
		for _, rec := range resp.Records {
			visit(rec)
		}
		next := firstNonEmpty(resp.NextPageToken, resp.NextPageTokenSnake)
		if next == "" {
			return nil
		}
		if _, seen := seenTokens[next]; seen {
			return errors.New("tekton results returned a repeated page token")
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
		return fmt.Errorf("tekton results returned HTTP %d", resp.StatusCode)
	}
}

func (c *TektonResultsClient) getHTTPClient(ctx context.Context) (*http.Client, error) {
	httpClient, _, err := c.ensureClients(ctx)
	return httpClient, err
}

func (c *TektonResultsClient) getStreamClient(ctx context.Context) (*http.Client, error) {
	_, streamClient, err := c.ensureClients(ctx)
	return streamClient, err
}

func (c *TektonResultsClient) ensureClients(ctx context.Context) (*http.Client, *http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.httpClient != nil && c.streamClient != nil && time.Since(c.certLoaded) < 5*time.Minute {
		return c.httpClient, c.streamClient, nil
	}

	rootCAs, err := x509.SystemCertPool()
	if err != nil || rootCAs == nil {
		rootCAs = x509.NewCertPool()
	}

	pemBytes, err := c.loadTLSCA(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(pemBytes) > 0 && !rootCAs.AppendCertsFromPEM(pemBytes) {
		return nil, nil, fmt.Errorf("failed to parse Tekton Results TLS certificate PEM")
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    rootCAs,
	}
	transport.ResponseHeaderTimeout = 15 * time.Second
	c.httpClient = &http.Client{Timeout: tektonResultsTimeout, Transport: transport}
	c.streamClient = &http.Client{Timeout: 0, Transport: transport}
	c.certLoaded = time.Now()
	return c.httpClient, c.streamClient, nil
}

func (c *TektonResultsClient) loadTLSCA(ctx context.Context) ([]byte, error) {
	if c.caPath != "" {
		b, err := os.ReadFile(c.caPath)
		if err != nil {
			return nil, fmt.Errorf("read tekton_results_ca_path %q: %w", c.caPath, err)
		}
		return b, nil
	}
	if c.tlsSecretNS == "" || c.tlsSecretName == "" || c.data.client == nil {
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
	if c.data.pool != nil {
		if rc, err := c.data.pool.RESTConfigFor(biz.DefaultControlLocation, ns.DevOps.Product); err == nil && rc != nil {
			if tok := strings.TrimSpace(rc.BearerToken); tok != "" {
				return tok
			}
			if rc.BearerTokenFile != "" {
				if raw, err := os.ReadFile(rc.BearerTokenFile); err == nil {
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

func decodeTektonRecord[T metav1.Object](rec tektonResultsRecord, namespace string, dst T) error {
	if !strings.HasPrefix(rec.Name, namespace+"/results/") {
		return biz.ErrConflict
	}
	rawValue := strings.TrimSpace(rec.Data.Value)
	if rawValue == "" {
		return errors.New("empty record payload")
	}
	rawJSON, err := base64.StdEncoding.DecodeString(rawValue)
	if err != nil {
		return fmt.Errorf("decode record value base64: %w", err)
	}
	if err := json.Unmarshal(rawJSON, dst); err != nil {
		return fmt.Errorf("unmarshal archived tekton record: %w", err)
	}
	if dst.GetNamespace() != namespace {
		return biz.ErrConflict
	}
	if dst.GetUID() == "" && rec.UID != "" {
		dst.SetUID(types.UID(rec.UID))
	}
	return nil
}

func decodeTektonResultsLogRecord(rec tektonResultsRecord) (TektonResultLogRecord, bool) {
	out := TektonResultLogRecord{
		Name: strings.TrimSpace(rec.Name),
		UID:  strings.TrimSpace(rec.UID),
	}
	if rawValue := strings.TrimSpace(rec.Data.Value); rawValue != "" {
		if rawJSON, err := base64.StdEncoding.DecodeString(rawValue); err == nil {
			var payload tektonResultsLogPayload
			if json.Unmarshal(rawJSON, &payload) == nil {
				out.Name = firstNonEmpty(payload.Name, out.Name)
				out.UID = firstNonEmpty(payload.UID, out.UID)
				out.ResourceUID = strings.TrimSpace(payload.Spec.Resource.UID)
				out.ResourceKind = strings.TrimSpace(payload.Spec.Resource.Kind)
				out.ResourceName = strings.TrimSpace(payload.Spec.Resource.Name)
			}
		}
	}
	if out.UID == "" {
		_, out.UID = parseResultsLogReference(out.Name)
	}
	return out, out.UID != "" || out.Name != ""
}

func resolveResultUID(pr *tektonv1.PipelineRun) string {
	if ann := strings.TrimSpace(pr.Annotations["results.tekton.dev/result"]); ann != "" {
		ref := strings.Trim(ann, "/")
		if !strings.Contains(ref, "/") {
			return ref
		}
		id, ok := strings.CutPrefix(ref, pr.Namespace+"/results/")
		if !ok || strings.Contains(id, "/") {
			return ""
		}
		return id
	}
	return strings.TrimSpace(string(pr.UID))
}

func parseResultsLogReference(ref string) (resultUID, logUID string) {
	trimmed := strings.Trim(strings.TrimSpace(ref), "/")
	if trimmed == "" {
		return "", ""
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) == 1 {
		return "", parts[0]
	}
	for i := 0; i < len(parts)-1; i++ {
		switch parts[i] {
		case "results":
			resultUID = strings.TrimSpace(parts[i+1])
		case "logs", "records":
			logUID = strings.TrimSpace(parts[i+1])
		}
	}
	if logUID == "" {
		logUID = strings.TrimSpace(parts[len(parts)-1])
	}
	return resultUID, logUID
}

func resolveTaskRunLogTarget(
	pr *tektonv1.PipelineRun,
	tr *tektonv1.TaskRun,
	logs []TektonResultLogRecord,
) (resultUID, logUID string) {
	fallbackResultUID := resolveResultUID(pr)
	if ann := strings.TrimSpace(tr.Annotations["results.tekton.dev/log"]); ann != "" {
		if strings.Contains(ann, "/") && !strings.HasPrefix(strings.TrimLeft(ann, "/"), pr.Namespace+"/results/") {
			return "", ""
		}
		resUID, lUID := parseResultsLogReference(ann)
		if resUID == "" {
			resUID = fallbackResultUID
		}
		if lUID != "" {
			return resUID, lUID
		}
	}
	trUID := strings.TrimSpace(string(tr.UID))
	trName := strings.TrimSpace(tr.Name)
	for _, rec := range logs {
		if strings.Contains(rec.Name, "/") && !strings.HasPrefix(strings.TrimLeft(rec.Name, "/"), pr.Namespace+"/results/") {
			continue
		}
		uidMatch := trUID != "" && rec.ResourceUID == trUID
		nameMatch := rec.ResourceUID == "" && trName != "" && rec.ResourceName == trName && (rec.ResourceKind == "" || strings.EqualFold(rec.ResourceKind, "TaskRun"))
		if !uidMatch && !nameMatch {
			continue
		}
		resUID, lUID := parseResultsLogReference(rec.Name)
		lUID = firstNonEmpty(lUID, rec.UID)
		resUID = firstNonEmpty(resUID, fallbackResultUID)
		if lUID != "" {
			return resUID, lUID
		}
	}
	return "", ""
}

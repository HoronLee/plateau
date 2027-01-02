package data

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	oidcv1 "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	securityoidc "github.com/HoronLee/plateau/security/oidc"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	clhttp "github.com/Servora-Kit/servora/transport/client/http"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/durationpb"
	corev1 "k8s.io/api/core/v1"
)

const (
	argoServiceName       = "argocd-server"
	argoHTTPTimeout       = 10 * time.Second
	argoLogMaxBytes       = 8 << 20 // 8 MiB per stream safety cap
	argoLogBatchLines     = 64
	argoLogFlushInterval  = 80 * time.Millisecond
	argoLogKeepAliveEvery = 20 * time.Second
)

// ArgoCDClient invokes argocd-server's official ApplicationService API via servora/transport/client/http.
type ArgoCDClient struct {
	dialer       *clhttp.Dialer
	appNamespace string
}

// NewArgoCDClient constructs an ArgoCDClient backed by Servora's shared HTTP Dialer and OIDC client_credentials middleware.
func NewArgoCDClient(
	d *Data,
	oidcCfg *oidcv1.OIDCClient,
	obs *obsv1.Observability,
	mtc *metrics.Metrics,
	logger *slog.Logger,
) (*ArgoCDClient, func(), error) {
	baseURL := strings.TrimRight(strings.TrimSpace(d.cfg.GetArgocdInternalUrl()), "/")
	if baseURL == "" {
		return nil, nil, fmt.Errorf("devops argocd client: argocd_internal_url is empty")
	}
	tokenMW, tokenCleanup, err := securityoidc.NewServiceTokenMiddleware(oidcCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("devops argocd client: %w", err)
	}
	if logger == nil {
		logger = slog.Default()
	}
	dialer, dialerCleanup, err := clhttp.NewDialer(
		clhttp.WithConfig(&clientv1.Client{
			Services: []*clientv1.Client_Service{{
				Name: argoServiceName,
				Endpoints: []*clientv1.Client_Endpoint{{
					Protocol: clhttp.Type,
					Endpoint: baseURL,
					Timeout:  durationpb.New(argoHTTPTimeout),
				}},
			}},
		}),
		clhttp.WithObservability(obs, mtc, logger.With("scope", "devops/client/argocd")),
		clhttp.WithoutCircuitBreaker(),
		clhttp.WithMiddleware(tokenMW),
	)
	if err != nil {
		tokenCleanup()
		return nil, nil, fmt.Errorf("devops argocd client: %w", err)
	}
	return &ArgoCDClient{
		dialer:       dialer,
		appNamespace: ns.DefaultArgoCDNamespace,
	}, func() {
		dialerCleanup()
		tokenCleanup()
	}, nil
}

type argoApplicationList struct {
	Items []argoApplication `json:"items"`
}

type argoApplication struct {
	Metadata argoObjectMeta        `json:"metadata"`
	Status   argoApplicationStatus `json:"status"`
}

type argoObjectMeta struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	UID         string            `json:"uid"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

type argoApplicationStatus struct {
	Sync           argoSyncStatus        `json:"sync"`
	Health         argoHealthStatus      `json:"health"`
	Summary        argoSummary           `json:"summary"`
	OperationState *argoOperationState   `json:"operationState"`
	Conditions     []argoAppCondition    `json:"conditions"`
	Resources      []argoResourceStatus  `json:"resources"`
	History        []argoRevisionHistory `json:"history"`
}

type argoSyncStatus struct {
	Status   string `json:"status"`
	Revision string `json:"revision"`
}

type argoHealthStatus struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type argoSummary struct {
	Images       []string `json:"images"`
	ExternalURLs []string `json:"externalURLs"`
}

type argoOperationState struct {
	Phase      string          `json:"phase"`
	Message    string          `json:"message"`
	FinishedAt string          `json:"finishedAt"`
	SyncResult *argoSyncResult `json:"syncResult"`
}

type argoSyncResult struct {
	Revision  string                   `json:"revision"`
	Resources []argoSyncResultResource `json:"resources"`
}

type argoSyncResultResource struct {
	Group     string `json:"group"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

type argoAppCondition struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type argoResourceStatus struct {
	Group     string           `json:"group"`
	Version   string           `json:"version"`
	Kind      string           `json:"kind"`
	Namespace string           `json:"namespace"`
	Name      string           `json:"name"`
	Status    string           `json:"status"`
	Health    argoHealthStatus `json:"health"`
}

type argoRevisionHistory struct {
	ID         int64  `json:"id"`
	Revision   string `json:"revision"`
	DeployedAt string `json:"deployedAt"`
}

type argoApplicationTree struct {
	Nodes []argoResourceNode `json:"nodes"`
}

type argoResourceRef struct {
	Group     string `json:"group"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	UID       string `json:"uid"`
}

type argoInfoItem struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type argoNetworkingInfo struct {
	ExternalURLs []string `json:"externalURLs"`
}

type argoResourceNode struct {
	argoResourceRef
	ParentRefs     []argoResourceRef   `json:"parentRefs"`
	Health         *argoHealthStatus   `json:"health"`
	Images         []string            `json:"images"`
	Info           []argoInfoItem      `json:"info"`
	NetworkingInfo *argoNetworkingInfo `json:"networkingInfo"`
}

type argoResourceResponse struct {
	Manifest string `json:"manifest"`
}

type argoLogStreamFrame struct {
	Result *struct {
		Content      string `json:"content"`
		TimeStampStr string `json:"timeStampStr"`
		Last         bool   `json:"last"`
	} `json:"result"`
	Error *struct {
		GRPCCode int    `json:"grpc_code"`
		HTTPCode int    `json:"http_code"`
		Message  string `json:"message"`
	} `json:"error"`
}

func (c *ArgoCDClient) listApplications(ctx context.Context, appProject string) ([]argoApplication, error) {
	q := url.Values{"appNamespace": {c.appNamespace}}
	if appProject != "" {
		q.Set("projects", appProject)
	}
	var out argoApplicationList
	if err := c.invokeJSON(ctx, "/api/v1/applications", q, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *ArgoCDClient) getApplication(ctx context.Context, name string) (*argoApplication, error) {
	var out argoApplication
	err := c.invokeJSON(ctx, "/api/v1/applications/"+url.PathEscape(name), url.Values{"appNamespace": {c.appNamespace}}, &out)
	if errors.Is(err, biz.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *ArgoCDClient) getResourceTree(ctx context.Context, name string) (*argoApplicationTree, error) {
	var out argoApplicationTree
	if err := c.invokeJSON(ctx, "/api/v1/applications/"+url.PathEscape(name)+"/resource-tree", url.Values{"appNamespace": {c.appNamespace}}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *ArgoCDClient) getResource(ctx context.Context, appName string, ref argoResourceRef) (string, error) {
	q := url.Values{
		"appNamespace": {c.appNamespace},
		"namespace":    {ref.Namespace},
		"resourceName": {ref.Name},
		"version":      {ref.Version},
		"group":        {ref.Group},
		"kind":         {ref.Kind},
	}
	var out argoResourceResponse
	if err := c.invokeJSON(ctx, "/api/v1/applications/"+url.PathEscape(appName)+"/resource", q, &out); err != nil {
		return "", err
	}
	return out.Manifest, nil
}

func (c *ArgoCDClient) listResourceEvents(
	ctx context.Context,
	appName, resourceNS, resourceName, resourceUID string,
) ([]corev1.Event, error) {
	q := url.Values{
		"appNamespace":      {c.appNamespace},
		"resourceNamespace": {resourceNS},
		"resourceName":      {resourceName},
	}
	if resourceUID != "" {
		q.Set("resourceUID", resourceUID)
	}
	var out corev1.EventList
	if err := c.invokeJSON(ctx, "/api/v1/applications/"+url.PathEscape(appName)+"/events", q, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *ArgoCDClient) streamPodLogs(
	ctx context.Context,
	appName, namespace, podName, container string,
	follow, previous bool,
	tailLines int32,
	onWait func() error,
	emit func(lines []string, truncated bool) error,
) (bool, error) {
	q := url.Values{
		"appNamespace": {c.appNamespace},
		"namespace":    {namespace},
		"follow":       {strconv.FormatBool(follow)},
		"previous":     {strconv.FormatBool(previous)},
		"timestamps":   {"true"},
	}
	if container != "" {
		q.Set("container", container)
	}
	if tailLines > 0 {
		q.Set("tailLines", strconv.Itoa(int(tailLines)))
	}

	path := fmt.Sprintf("/api/v1/applications/%s/pods/%s/logs?%s", url.PathEscape(appName), url.PathEscape(podName), q.Encode())

	var (
		truncated   bool
		consumeDone bool
		consumeErr  error
	)
	err := c.dialer.InvokeStream(ctx, argoServiceName, http.MethodGet, path, nil, func(streamCtx context.Context, body io.Reader) error {
		consumeDone = true
		truncated, consumeErr = consumeArgoLogStream(streamCtx, body, onWait, emit)
		return consumeErr
	})
	if consumeDone {
		return truncated, consumeErr
	}
	var se *kerrors.Error
	if errors.As(err, &se) && se.Code == http.StatusBadRequest {
		// Container is still waiting to start or has no previous crash output.
		return false, nil
	}
	return false, classifyArgoError(ctx, path, err)
}

func (c *ArgoCDClient) invokeJSON(ctx context.Context, path string, query url.Values, dst any) error {
	client, err := c.dialer.Dial(ctx, argoServiceName)
	if err != nil {
		return fmt.Errorf("%w: dial argocd: %w", biz.ErrClusterUnavailable, err)
	}
	fullPath := path
	if len(query) > 0 {
		fullPath += "?" + query.Encode()
	}
	if err := client.Invoke(ctx, http.MethodGet, fullPath, nil, dst); err != nil {
		return classifyArgoError(ctx, path, err)
	}
	return nil
}

func classifyArgoError(ctx context.Context, path string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var se *kerrors.Error
	if errors.As(err, &se) {
		status := int(se.Code)
		msg := cmp.Or(strings.TrimSpace(se.Message), http.StatusText(status))
		// Argo CD returns 403 PermissionDenied with "applications ... not found" when an Application does not exist.
		if status == http.StatusNotFound ||
			(status == http.StatusForbidden && strings.Contains(strings.ToLower(msg), "not found")) {
			return fmt.Errorf("%w: %s", biz.ErrNotFound, msg)
		}
		if status == http.StatusBadRequest {
			return biz.InvalidSpecf("%s", msg)
		}
		return fmt.Errorf("%w: argocd %s status %d: %s", biz.ErrClusterUnavailable, path, status, msg)
	}
	return fmt.Errorf("%w: request argocd %s: %w", biz.ErrClusterUnavailable, path, err)
}

func consumeArgoLogStream(
	ctx context.Context,
	body io.Reader,
	onWait func() error,
	emit func(lines []string, truncated bool) error,
) (bool, error) {
	type readItem struct {
		raw string
		eof bool
		err error
	}
	lineCh := make(chan readItem, argoLogBatchLines)
	go func() {
		defer close(lineCh)
		reader := bufio.NewReaderSize(body, 32*1024)
		for {
			line, readErr := k8s.ReadLineUnbounded(reader)
			if line != "" || readErr == nil {
				select {
				case lineCh <- readItem{raw: line}:
				case <-ctx.Done():
					return
				}
			}
			if readErr != nil {
				item := readItem{err: readErr}
				if errors.Is(readErr, io.EOF) {
					item = readItem{eof: true}
				}
				select {
				case lineCh <- item:
				case <-ctx.Done():
				}
				return
			}
		}
	}()

	var (
		batch      []string
		totalBytes int64
		truncated  bool
	)
	flush := func(markTruncated bool) error {
		if len(batch) == 0 && !markTruncated {
			return nil
		}
		out := batch
		batch = nil
		return emit(out, markTruncated)
	}

	flushTicker := time.NewTicker(argoLogFlushInterval)
	defer flushTicker.Stop()
	pingTicker := time.NewTicker(argoLogKeepAliveEvery)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return truncated, ctx.Err()
		case <-flushTicker.C:
			if err := flush(false); err != nil {
				return truncated, err
			}
		case <-pingTicker.C:
			if onWait != nil {
				if err := onWait(); err != nil {
					return truncated, err
				}
			}
		case item, ok := <-lineCh:
			if !ok || item.eof {
				return truncated, flush(false)
			}
			if item.err != nil {
				_ = flush(false)
				if ctx.Err() != nil {
					return truncated, ctx.Err()
				}
				return truncated, fmt.Errorf("%w: read argocd log stream: %w", biz.ErrClusterUnavailable, item.err)
			}
			raw := strings.TrimSpace(item.raw)
			if raw == "" {
				continue
			}
			var frame argoLogStreamFrame
			if err := json.Unmarshal([]byte(raw), &frame); err != nil {
				continue
			}
			if frame.Error != nil {
				_ = flush(false)
				if frame.Error.HTTPCode == http.StatusBadRequest || frame.Error.GRPCCode == 3 {
					return truncated, nil
				}
				if frame.Error.HTTPCode == http.StatusNotFound || frame.Error.GRPCCode == 5 {
					return truncated, biz.ErrNotFound
				}
				return truncated, fmt.Errorf("%w: %s", biz.ErrClusterUnavailable, frame.Error.Message)
			}
			if frame.Result == nil {
				continue
			}
			if frame.Result.Last && frame.Result.Content == "" {
				return truncated, flush(false)
			}

			formatted := frame.Result.Content
			if ts := strings.TrimSpace(frame.Result.TimeStampStr); ts != "" && !strings.HasPrefix(formatted, ts) {
				formatted = ts + " " + formatted
			}
			totalBytes += int64(len(formatted)) + 1
			if totalBytes > argoLogMaxBytes {
				return true, flush(true)
			}
			batch = append(batch, formatted)
			if frame.Result.Last {
				return truncated, flush(false)
			}
			if len(batch) >= argoLogBatchLines {
				if err := flush(false); err != nil {
					return truncated, err
				}
			}
		}
	}
}

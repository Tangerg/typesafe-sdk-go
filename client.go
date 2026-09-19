package typesafe

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Defaults for the settings [ClientOptions] leaves unset and the environment
// does not supply.
const (
	// DefaultBaseURL is the production API root.
	DefaultBaseURL = "https://api.typesafe.ai"
	// DefaultModel is the model used by a request that names none. The
	// "-latest" suffix tracks the newest release of that model family.
	DefaultModel = "jev-latest"
)

// ClientOptions configures a [Client]. The zero value is usable as long as
// [EnvAPIKey] is set in the environment.
//
// Every string setting falls back to its environment variable and then to the
// SDK default, in that order.
type ClientOptions struct {
	// APIKey authenticates every request. It falls back to [EnvAPIKey], and
	// [NewClient] fails with [ErrNoAPIKey] when neither supplies one.
	APIKey string
	// BaseURL is an absolute HTTP(S) API root, optionally with a path prefix,
	// without credentials, query, or fragment. It falls back to [EnvBaseURL]
	// and then [DefaultBaseURL]. Trailing slashes are removed.
	BaseURL string
	// DefaultModel answers requests that leave [SystemOneRequest.Model] empty.
	// It falls back to [EnvDefaultModel] and then [DefaultModel].
	DefaultModel string
	// Timeout bounds each attempt, not the call as a whole: a retried call may
	// take several times as long. Bound the whole call with its
	// [context.Context]. Zero means [DefaultTimeout].
	Timeout time.Duration
	// Retry replaces the SDK's retry policy. Nil means [DefaultRetryPolicy].
	Retry *RetryPolicy
	// Header is sent with every request. Per-call headers in
	// [RequestOptions.Header] override it, and neither can displace the headers
	// this package sets to authenticate and identify the request.
	Header http.Header
	// HTTPClient supplies HTTP settings. Nil uses [http.DefaultClient].
	// The client is copied; its Transport and Jar remain shared. Without an
	// explicit CheckRedirect, redirects are returned as [*APIError] responses
	// so credentials and state stay at the configured endpoint.
	//
	// Any timeout on it applies to the whole attempt including the body, as
	// Timeout already does. Set its Transport to route through a proxy, pin
	// TLS, or observe traffic.
	HTTPClient *http.Client
	// Logger records request and response activity: summaries at info, and
	// full headers and bodies at debug. Credential headers are redacted;
	// bodies are not, and yours may hold the data you are evaluating.
	//
	// Nil means no logging, unless [EnvLogLevel] is set, which installs a
	// stderr logger at that level.
	Logger *slog.Logger
}

// RequestOptions overrides client settings for one call. A nil *RequestOptions,
// and every zero field of a non-nil one, inherits the client's setting.
type RequestOptions struct {
	// Timeout replaces [ClientOptions.Timeout] for each attempt of this call.
	Timeout time.Duration
	// Retry replaces the client's retry policy for this call, in full: it is a
	// complete policy and not a patch. See [RetryPolicy].
	Retry *RetryPolicy
	// Header is merged over [ClientOptions.Header] for this call.
	Header http.Header
}

// Headers this package reads or writes, spelled in [http.Header] canonical
// form. Writing them any other way still reaches the wire canonicalized, but
// leaves the literal here disagreeing with the one a reader greps for.
const (
	requestIDHeader  = "X-Typesafe-Request-Id"
	retryCountHeader = "X-Typesafe-Retry-Count"
	sdkHeader        = "X-Typesafe-Sdk"
	runtimeHeader    = "X-Typesafe-Runtime"
)

// A Client is a connection-pooled handle for the TypeSafe API. It is safe for
// concurrent use, and one client should be shared for the life of a program so
// that its underlying connections are reused.
type Client struct {
	apiKey       string
	baseURL      string
	defaultModel string
	timeout      time.Duration
	retry        RetryPolicy
	header       http.Header
	httpClient   *http.Client
	logger       *slog.Logger

	// requests numbers calls for [call.tag].
	requests atomic.Int64
}

// NewClient returns a client for the TypeSafe API.
//
// Options may be nil, which configures the client entirely from the
// environment. It returns an error when no API key is available, or when a
// setting is one this package refuses.
func NewClient(options *ClientOptions) (*Client, error) {
	var opts ClientOptions
	if options != nil {
		opts = *options
	}

	apiKey := fromCodeOrEnv(opts.APIKey, EnvAPIKey, "")
	if apiKey == "" {
		return nil, fmt.Errorf("%w: pass ClientOptions.APIKey or set %s", ErrNoAPIKey, EnvAPIKey)
	}

	baseURL := strings.TrimRight(fromCodeOrEnv(opts.BaseURL, EnvBaseURL, DefaultBaseURL), "/")
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errorf("BaseURL is not an absolute URL with an http or https scheme")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(baseURL, "#") {
		return nil, errorf("BaseURL must be an API root without credentials, a query, or a fragment")
	}

	if opts.Timeout < 0 {
		return nil, errorf("Timeout must not be negative, got %s", opts.Timeout)
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}

	retry := DefaultRetryPolicy()
	if opts.Retry != nil {
		if err = opts.Retry.validate("Retry"); err != nil {
			return nil, err
		}
		retry = opts.Retry.clone()
	}

	logger, err := resolveLogger(opts.Logger)
	if err != nil {
		return nil, err
	}

	httpClient := *http.DefaultClient
	if opts.HTTPClient != nil {
		httpClient = *opts.HTTPClient
	}
	if httpClient.CheckRedirect == nil {
		httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}

	return &Client{
		apiKey:       apiKey,
		baseURL:      baseURL,
		defaultModel: fromCodeOrEnv(opts.DefaultModel, EnvDefaultModel, DefaultModel),
		timeout:      timeout,
		retry:        retry,
		header:       opts.Header.Clone(),
		httpClient:   &httpClient,
		logger:       logger,
	}, nil
}

// BaseURL reports the API root the client sends to, without a trailing slash.
func (c *Client) BaseURL() string { return c.baseURL }

// DefaultModel reports the model used by requests that name none.
func (c *Client) DefaultModel() string { return c.defaultModel }

// Timeout reports the per-attempt timeout.
func (c *Client) Timeout() time.Duration { return c.timeout }

// Retry reports a copy of the client's retry policy. Changing it does not
// affect the client; pass a policy to [NewClient] or [RequestOptions] instead.
func (c *Client) Retry() RetryPolicy { return c.retry.clone() }

// SystemOne answers named questions about text or structured state.
//
// Each question is evaluated in parallel and in isolation against the same
// state, and comes back as a probability distribution rather than as prose to
// parse. Retrieve the answers with [Answers.Noul], [Answers.Choice], and
// [Answers.Score], which name the type each question should have produced.
//
// It returns an [*APIError] for a non-2xx response that outlived the retry
// policy, a [*ConnectionError] for a request that never completed, and ctx's
// error when the caller gives up.
func (c *Client) SystemOne(ctx context.Context, request *SystemOneRequest, options *RequestOptions) (*SystemOneResult, error) {
	if request == nil {
		return nil, errorf("a request is required")
	}
	// Copied rather than assigned into the caller's request, which is theirs
	// and may be reused for another call against another client.
	payload := *request
	if payload.Model == "" {
		payload.Model = c.defaultModel
	}

	var result SystemOneResult
	meta, err := c.do(ctx, http.MethodPost, "/v1/systemone", &payload, options, &result)
	if err != nil {
		return nil, err
	}
	result.Meta = meta
	if err = result.validate(); err != nil {
		return nil, err
	}
	return &result, nil
}

// ListModels reports the models available to the account.
func (c *Client) ListModels(ctx context.Context, options *RequestOptions) (*ModelList, error) {
	var result ModelList
	meta, err := c.do(ctx, http.MethodGet, "/v1/models", nil, options, &result)
	if err != nil {
		return nil, err
	}
	result.Meta = meta
	if err = result.validate(); err != nil {
		return nil, err
	}
	return &result, nil
}

// newCall resolves the settings of one call and encodes its body, so that a
// refused setting or an unencodable request costs no network attempt.
func (c *Client) newCall(method, path string, body any, options *RequestOptions) (*call, error) {
	var opts RequestOptions
	if options != nil {
		opts = *options
	}

	timeout := c.timeout
	switch {
	case opts.Timeout < 0:
		return nil, errorf("RequestOptions.Timeout must not be negative, got %s", opts.Timeout)
	case opts.Timeout > 0:
		timeout = opts.Timeout
	}

	retry := c.retry
	if opts.Retry != nil {
		if err := opts.Retry.validate("RequestOptions.Retry"); err != nil {
			return nil, err
		}
		retry = opts.Retry.clone()
	}

	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			return nil, errorf("encoding the request body: %w", err)
		}
	}

	return &call{
		httpClient: c.httpClient,
		logger:     c.logger,
		tag:        fmt.Sprintf("#%d %s %s", c.requests.Add(1), method, path),
		method:     method,
		url:        c.baseURL + path,
		body:       encoded,
		baseHeader: c.requestHeader(opts.Header, encoded),
		timeout:    timeout,
		retry:      retry,
	}, nil
}

// do runs one API call to completion and decodes a successful response into out.
func (c *Client) do(ctx context.Context, method, path string, body any, options *RequestOptions, out any) (Meta, error) {
	call, err := c.newCall(method, path, body, options)
	if err != nil {
		return Meta{}, err
	}
	meta, err := call.send(ctx)
	if err != nil {
		return Meta{}, err
	}
	if err = meta.decode(out); err != nil {
		return meta, errorf("%s: decoding %s: %w", call.tag, meta.describe(), err)
	}
	return meta, nil
}

// requestHeader assembles the headers for a request.
//
// The caller's headers are laid down first so that the headers below can
// overwrite them: a default header that displaced the Authorization or the
// content type would break the request in a way that is tedious to diagnose,
// and there is no use for that freedom worth the risk.
func (c *Client) requestHeader(callHeader http.Header, body []byte) http.Header {
	header := make(http.Header, len(c.header)+len(callHeader)+6)
	mergeHeader(header, c.header)
	mergeHeader(header, callHeader)

	header.Set("Authorization", "Bearer "+c.apiKey)
	header.Set("Accept", "application/json")
	header.Set("User-Agent", userAgent)
	header.Set(sdkHeader, userAgent)
	header.Set(runtimeHeader, runtimeDescription)
	header.Del(retryCountHeader)
	if body == nil {
		header.Del("Content-Type")
	} else {
		header.Set("Content-Type", "application/json")
	}
	return header
}

// mergeHeader copies src over dst, one whole field at a time, canonicalizing
// each name.
//
// Canonicalizing is what makes the overwrite in [Client.requestHeader] total. A
// caller's header map built as a literal keeps whatever capitalization it was
// written with, and a stray "authorization" that did not collide with the
// canonical "Authorization" would be sent alongside it rather than replaced by
// it, leaving the request with two.
func mergeHeader(dst, src http.Header) {
	for name, values := range src {
		dst[textproto.CanonicalMIMEHeaderKey(name)] = slices.Clone(values)
	}
}

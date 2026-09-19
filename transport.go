package typesafe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

// A call owns the resolved settings and encoded body shared by its attempts.
type call struct {
	httpClient *http.Client
	logger     *slog.Logger
	// tag numbers the call in the log. Concurrent calls interleave there, and
	// the attempts within one have to be tellable apart.
	tag        string
	method     string
	url        string
	body       []byte
	baseHeader http.Header
	timeout    time.Duration
	retry      RetryPolicy
}

// send makes attempts until one succeeds, one fails in a way the policy does
// not retry, or the retries run out.
func (c *call) send(ctx context.Context) (Meta, error) {
	logger := c.logger
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return Meta{}, errorf("%s: %w", c.tag, contextError(ctx))
		}
		retriesLeft := c.retry.MaxRetries - attempt
		header := c.headerFor(attempt)
		logger.DebugContext(ctx, "sending request",
			"request", c.tag, "attempt", attempt, "url", c.url,
			"header", redactedHeader(header), "body", jsonBody(c.body))

		started := time.Now()
		meta, err := c.attempt(ctx, header)
		if err != nil {
			if ctx.Err() != nil {
				return Meta{}, errorf("%s: %w", c.tag, contextError(ctx))
			}
			logger.InfoContext(ctx, "attempt failed",
				"request", c.tag, "attempt", attempt, "elapsed", time.Since(started), "error", err)
			if retriesLeft <= 0 || !c.retry.retriesError(err) {
				return Meta{}, err
			}
			if err = c.backOff(ctx, attempt, retriesLeft, err.Error(), nil); err != nil {
				return Meta{}, err
			}
			continue
		}

		logger.InfoContext(ctx, "received response",
			"request", c.tag, "attempt", attempt, "status", meta.Status,
			"elapsed", time.Since(started), "requestID", meta.RequestID)
		logger.DebugContext(ctx, "response content",
			"request", c.tag, "attempt", attempt,
			"header", redactedHeader(meta.Header), "body", jsonBody(meta.Body))
		if meta.Status >= 200 && meta.Status < 300 {
			return meta, nil
		}

		if retriesLeft <= 0 || !c.retry.RetriesStatus(meta.Status) {
			return Meta{}, meta.apiError()
		}
		if err = c.backOff(ctx, attempt, retriesLeft, strconv.Itoa(meta.Status), meta.Header); err != nil {
			return Meta{}, err
		}
	}
}

// headerFor returns the headers of one zero-based attempt.
//
// The copy is per attempt because the header travels into the transport, and
// one attempt's retry count must not survive into the next.
func (c *call) headerFor(attempt int) http.Header {
	header := c.baseHeader.Clone()
	if attempt > 0 {
		header.Set(retryCountHeader, strconv.Itoa(attempt))
	}
	return header
}

// errAttemptTimeout distinguishes this package's per-attempt deadline from a
// deadline the caller's own context carried, which must not be retried.
var errAttemptTimeout = errors.New("attempt timeout")

// attempt makes one HTTP round trip and reads the whole response body under the
// attempt's timeout, so that a server that stalls mid-body is a failure this
// package can retry rather than one the caller discovers later.
func (c *call) attempt(ctx context.Context, header http.Header) (Meta, error) {
	attemptCtx, cancel := context.WithTimeoutCause(ctx, c.timeout, errAttemptTimeout)
	defer cancel()

	var body io.Reader
	if c.body != nil {
		body = bytes.NewReader(c.body)
	}
	request, err := http.NewRequestWithContext(attemptCtx, c.method, c.url, body)
	if err != nil {
		return Meta{}, errorf("building the request: %w", err)
	}
	request.Header = header

	response, err := c.httpClient.Do(request)
	if err != nil {
		return Meta{}, c.failed(ctx, attemptCtx, err)
	}
	raw, err := io.ReadAll(response.Body)
	// The body has been read to the end or has failed; either way its Close
	// tells the caller nothing they can act on, and the read error is the one
	// worth reporting.
	_ = response.Body.Close()
	if err != nil {
		return Meta{}, c.failed(ctx, attemptCtx, err)
	}
	return Meta{
		RequestID: response.Header.Get(requestIDHeader),
		Status:    response.StatusCode,
		Header:    response.Header,
		Body:      raw,
	}, nil
}

// failed classifies an attempt that produced no complete response.
//
// Caller cancellation is never a transport failure. Both the attempt deadline
// and transport timeouts match DeadlineExceeded; only our deadline has a known
// duration to report in ConnectionError.Timeout.
func (c *call) failed(ctx, attemptCtx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	if errors.Is(context.Cause(attemptCtx), errAttemptTimeout) {
		return &ConnectionError{Timeout: c.timeout, Err: fmt.Errorf("%w: %w", context.DeadlineExceeded, err)}
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		err = errors.Join(context.DeadlineExceeded, err)
	}
	return &ConnectionError{Err: err}
}

func contextError(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)
	if errors.Is(err, cause) {
		return err
	}
	return errors.Join(err, cause)
}

// backOff waits before the next attempt, and reports the caller's error if they
// give up while it waits.
func (c *call) backOff(ctx context.Context, attempt, retriesLeft int, reason string, header http.Header) error {
	delay := c.retry.Delay(attempt, header, rand.Float64)
	c.logger.InfoContext(ctx, "retrying",
		"request", c.tag, "retry", attempt+1, "of", attempt+retriesLeft, "in", delay, "after", reason)

	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return errorf("%s: waiting to retry: %w", c.tag, contextError(ctx))
	}
}

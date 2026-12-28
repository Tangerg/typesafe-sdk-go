# Changelog

## v0.2.0 (2026-12-28)

- **Migration:** `RetryPolicy.Delay` is removed. It took the random source that
  only tests need; the client is its only caller. `RetryPolicy` still describes
  the whole schedule.
- Name the package once in every error. An error from a JSON codec or a
  validation rule no longer repeats `typesafe: ` inside the one that reports it.
- Name the call, not only the endpoint, when a successful response carries no
  answers or no model list, and quote at most 200 characters of its body.

## v0.1.0 (2026-09-20)

- Keep every type with all of its receiver methods. Consolidate `Client`
  methods in `client.go` and HTTP metadata behavior in `meta.go`.
- Move question rules from the generic wire validator into each concrete
  question, request/result invariants into their models, and error
  classification/message extraction into `APIError`. Preserve validation of
  the exact encoded bytes without invoking custom marshalers again.
- Give each call its HTTP client and logger directly instead of coupling it
  to the entire SDK client.
- **Migration:** `UnknownAnswer.Type` is removed. Read `AnswerType()` and build
  unknown answers with `Raw` containing the complete JSON object and its `type`.
  Raw JSON is now the sole authority; standalone unknown answers also round-trip.
- **Migration:** Numbers in structured score legends and parsed API error
  bodies are `json.Number` rather than `float64`, preserving precision and range.
  Typed scores and probabilities are unchanged.
- Apply answer validation to direct `json.Unmarshal` as well as answer maps.
  Concrete answers require their matching `type` and non-null required fields;
  failed decodes leave the destination unchanged.
- Copy HTTP client settings and return redirects as 3xx `APIError` responses by
  default, keeping credentials and request bodies at the configured endpoint.
  Explicit `CheckRedirect` policies are honored.
- Redact credentials before passing headers to a logging handler, including
  API keys containing spaces. Share lossless body decoding between errors and
  debug logging, while rejecting trailing JSON in successful responses.
- Fix `APIError` target matching, bound unstructured error text, and retain
  nested fields named `body` in validation error paths.
- Validate the actual encoded request once before sending, including typed nils,
  custom JSON marshalers, content shapes, and `Extra` collisions. Validation now
  also runs when marshaling a `SystemOneRequest` directly.
- Follow the live score contract: accept 1–10 levels and reject null levels.
  Replace null score descriptions with text, objects, or arrays. Empty noul
  instructions now require at least one non-null criterion.
- Reject null/empty answer sets and missing or null fields of known answers.
  Typed answer accessors report nil values as errors instead of panicking.
- Preserve cancellation categories and custom causes; prevent canceled calls
  from starting attempts. Apply `RetryTimeout` to HTTP transport timeouts too.
- Bound retry-header conversion, keep exponential backoff exact at integer
  limits, and copy per-call retry policies before transport use.
- Reject BaseURL credentials, queries, fragments, and non-HTTP schemes.
- Log successful response content at debug level and redact response headers
  regardless of casing.
- Verify validation with live positive and negative cases, requiring the actual
  expected validation status rather than accepting any failed request.

## v0.0.1 (2026-09-18)

First release of the Go SDK for the TypeSafe AI API.

- `Client.SystemOne` for noul, choice, and score questions, with `Answers.Noul`,
  `Answers.Choice`, and `Answers.Score` naming the answer type at the point of
  use.
- `Client.ListModels`.
- Configuration from `ClientOptions`, then `TYPESAFE_API_KEY`,
  `TYPESAFE_BASE_URL`, `TYPESAFE_DEFAULT_MODEL`, and `TYPESAFE_LOG_LEVEL`, then
  the SDK defaults.
- Retries of 408, 429, and 5xx responses along with connection failures and
  timeouts, with exponential backoff, jitter, and `Retry-After` support.
- `*APIError` with class sentinels for `errors.Is`, `*ConnectionError` for
  requests that never completed, and the caller's own context error for
  cancellation.
- `log/slog` request and response logging with credential headers redacted.
- Request validation for the rules the service enforces, verified against the
  live API: a required `State`, a noul that carries a question in either
  `Instructions` or `Criteria`, a non-empty question name, 1 to 255 choice
  labels, and 2 to 10 score levels. Each is refused before a request is sent
  rather than after a 400.
- Integration tests (`-tags integration`) that check those limits from both
  sides, so a change to the service's rules fails a test instead of surprising
  a caller. Unit tests run against response payloads captured from the live
  service under `testdata/`.

See [Design notes](README.md#design-notes) for the choices behind the API shape.

package typesafe

import (
	"log/slog"
	"math"
	"net/http"
	"os"
	"strings"
)

// LevelOff is above every level [slog] defines, so a handler thresholded at it
// emits nothing. [ParseLevel] returns it for "off".
const LevelOff = slog.Level(math.MaxInt32)

// levelNames lists the accepted level names, from most to least verbose, for the
// errors that reject one.
const levelNames = "debug, info, warn, error, off"

// ParseLevel converts a level name, in any capitalization, to the level the SDK
// logs at. The names are debug, info, warn, error, and off; "warn" maps to
// [slog.LevelWarn] and "off" to [LevelOff].
func ParseLevel(name string) (slog.Level, error) {
	level, ok := parseLevel(name)
	if !ok {
		return 0, errorf("invalid log level %q; expected one of: %s", name, levelNames)
	}
	return level, nil
}

func parseLevel(name string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	case "off":
		return LevelOff, true
	default:
		return 0, false
	}
}

// resolveLogger returns the caller's logger, else one at the level [EnvLogLevel]
// names, else a silent one. Every record carries the SDK's identity as an
// attribute, which is the form a handler can filter on.
func resolveLogger(logger *slog.Logger) (*slog.Logger, error) {
	if logger != nil {
		return named(logger), nil
	}
	name, ok := readEnv(EnvLogLevel)
	if !ok {
		return named(slog.New(slog.DiscardHandler)), nil
	}
	level, ok := parseLevel(name)
	if !ok {
		return nil, errorf("invalid log level %q from %s; expected one of: %s", name, EnvLogLevel, levelNames)
	}
	if level == LevelOff {
		return named(slog.New(slog.DiscardHandler)), nil
	}
	return named(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))), nil
}

func named(logger *slog.Logger) *slog.Logger {
	return logger.With(slog.String("sdk", userAgent))
}

// redactedHeader masks credentials before the header reaches a caller's handler.
// A LogValuer would expose the original header to handlers that inspect values
// before resolving.
func redactedHeader(header http.Header) slog.Value {
	attrs := make([]slog.Attr, 0, len(header))
	for name, values := range header {
		masked := make([]string, len(values))
		for i, value := range values {
			masked[i] = redact(name, value)
		}
		attrs = append(attrs, slog.String(name, strings.Join(masked, ", ")))
	}
	return slog.GroupValue(attrs...)
}

// redact masks a header value that carries a credential, and returns any other
// value unchanged, including headers from custom transports with mixed casing.
func redact(name, value string) string {
	switch http.CanonicalHeaderKey(name) {
	case "Authorization", "Proxy-Authorization":
		scheme, secret, ok := strings.Cut(value, " ")
		if ok && (strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Basic")) {
			return scheme + " " + redactKey(secret)
		}
		return redactKey(value)
	case "X-Api-Key":
		return redactKey(value)
	// A cookie has no identifying prefix worth keeping.
	case "Cookie", "Set-Cookie":
		return "***"
	default:
		return value
	}
}

// minSecretForSuffix is the shortest secret whose last four characters are
// still a small enough fraction of it to disclose.
const minSecretForSuffix = 8

// redactKey masks a secret, keeping its last four characters only when they are a
// small enough fraction of it. API keys are opaque, including any spaces.
func redactKey(secret string) string {
	secret = strings.TrimSpace(secret)
	var tail string
	if len(secret) > minSecretForSuffix {
		tail = secret[len(secret)-4:]
	}
	return "***" + tail
}

// A jsonBody defers decoding until the handler records the body.
type jsonBody []byte

func (b jsonBody) LogValue() slog.Value {
	return slog.AnyValue(parseBody(b))
}

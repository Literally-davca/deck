package widgets

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"deck/internal/config"
)

const (
	nutDefaultPort      = "3493"
	nutTimeout          = 5 * time.Second
	nutMaxResponseBytes = 256 * 1024
	nutMaxLines         = 500
)

var nutUPSNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func (s *Service) evalUPSNut(ctx context.Context, boardSlug, itemID string, w *config.WidgetConfig, force bool) CacheResult {
	if w == nil {
		return CacheResult{Error: "UPS NUT widget not configured"}
	}
	ttl := parseDurationOr(w.Refresh, 15*time.Second)
	cacheKey := fmt.Sprintf("widget:%s:%s:ups-nut", boardSlug, itemID)
	return s.cache.GetOrFetch(ctx, cacheKey, ttl, force, func(ctx context.Context) (any, error) {
		addr, err := nutResolveTarget(w)
		if err != nil {
			return nil, err
		}
		explicitUPS, err := nutExtractExplicitUPS(w)
		if err != nil {
			return nil, err
		}
		warnBattery := optIntClamped(w.Options, "warn_battery", 20, 0, 100)
		upsName, vars, err := nutFetchVars(ctx, addr, explicitUPS)
		if err != nil {
			return nil, err
		}
		return nutBuildPayload(upsName, vars, warnBattery), nil
	})
}

func nutResolveTarget(w *config.WidgetConfig) (string, error) {
	if w == nil {
		return "", errors.New("NUT server target is required")
	}
	optPort, hasOptPort, err := nutExtractOptionPort(w.Options)
	if err != nil {
		return "", err
	}
	defaultPort := nutDefaultPort
	if hasOptPort {
		defaultPort = optPort
	}

	rawURL := strings.TrimSpace(w.URL)
	if rawURL != "" {
		host, port, err := nutParseHostPort(rawURL, defaultPort)
		if err != nil {
			return "", err
		}
		return net.JoinHostPort(host, port), nil
	}

	optHost := ""
	if w.Options != nil {
		if rawH, ok := w.Options["host"].(string); ok {
			if strings.ContainsAny(rawH, "\r\n\x00") {
				return "", errors.New("invalid NUT host")
			}
			optHost = strings.TrimSpace(rawH)
		}
	}
	if optHost == "" {
		return "", errors.New("NUT server host or URL is required")
	}
	host, port, err := nutParseHostPort(optHost, defaultPort)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(host, port), nil
}

func nutExtractOptionPort(opts map[string]any) (string, bool, error) {
	if opts == nil {
		return "", false, nil
	}
	raw, ok := opts["port"]
	if !ok || raw == nil {
		return "", false, nil
	}
	var p int
	switch v := raw.(type) {
	case int:
		p = v
	case int64:
		p = int(v)
	case int32:
		p = int(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return "", false, errors.New("invalid NUT port")
		}
		p = int(v)
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			return "", false, errors.New("invalid NUT port")
		}
		p = int(f)
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return "", false, nil
		}
		parsed, err := strconv.Atoi(s)
		if err != nil {
			return "", false, errors.New("invalid NUT port")
		}
		p = parsed
	default:
		return "", false, errors.New("invalid NUT port")
	}
	if p < 1 || p > 65535 {
		return "", false, errors.New("invalid NUT port")
	}
	return strconv.Itoa(p), true, nil
}

func nutParseHostPort(raw, defaultPort string) (string, string, error) {
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return "", "", errors.New("invalid NUT target")
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", errors.New("invalid NUT target URL")
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "nut" && scheme != "tcp" {
			return "", "", errors.New("invalid NUT target scheme; expected nut://, tcp://, or host[:port]")
		}
		if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return "", "", errors.New("invalid NUT target URL")
		}
		host := strings.TrimSpace(u.Hostname())
		if host == "" {
			return "", "", errors.New("NUT host is required")
		}
		port := u.Port()
		if port == "" {
			port = defaultPort
		} else if validPort, err := nutValidatePort(port); err != nil {
			return "", "", err
		} else {
			port = validPort
		}
		return host, port, nil
	}

	if host, port, err := net.SplitHostPort(raw); err == nil {
		if strings.TrimSpace(host) == "" {
			return "", "", errors.New("NUT host is required")
		}
		validPort, err := nutValidatePort(port)
		if err != nil {
			return "", "", err
		}
		return host, validPort, nil
	}

	// Bracketed IPv6 without port, e.g. "[::1]".
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		inner := raw[1 : len(raw)-1]
		if ip := net.ParseIP(inner); ip != nil {
			return inner, defaultPort, nil
		}
		return "", "", errors.New("invalid NUT IPv6 host")
	}

	// Bare IPv6 without brackets, e.g. "::1".
	if ip := net.ParseIP(raw); ip != nil {
		return raw, defaultPort, nil
	}

	// Reject ambiguous colons or URL-like schemes without "://" (e.g., "http:foo", "file:/etc/passwd").
	if strings.ContainsAny(raw, ":/?#\\") {
		return "", "", errors.New("invalid NUT target")
	}
	return raw, defaultPort, nil
}

func nutValidatePort(p string) (string, error) {
	n, err := strconv.Atoi(strings.TrimSpace(p))
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("invalid NUT port")
	}
	return strconv.Itoa(n), nil
}

func nutExtractExplicitUPS(w *config.WidgetConfig) (string, error) {
	if w == nil || w.Options == nil {
		return "", nil
	}
	raw, exists := w.Options["ups"]
	if !exists || raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", errors.New("invalid UPS name")
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", errors.New("invalid UPS name")
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", nil
	}
	return nutValidateUPSName(trimmed)
}

func nutValidateUPSName(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\r\n\x00") || !nutUPSNameRe.MatchString(name) {
		return "", errors.New("invalid UPS name")
	}
	return name, nil
}

func nutFetchVars(ctx context.Context, addr, explicitUPS string) (string, map[string]string, error) {
	dialCtx, cancel := context.WithTimeout(ctx, nutTimeout)
	defer cancel()

	dialer := net.Dialer{Timeout: nutTimeout}
	conn, err := dialer.DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return "", nil, sanitizeProxyError(err)
	}
	defer conn.Close()

	deadline := time.Now().Add(nutTimeout)
	if ctxDeadline, ok := dialCtx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	lr := &io.LimitedReader{R: conn, N: nutMaxResponseBytes + 1}
	br := bufio.NewReaderSize(lr, 8192)
	lines := 0

	upsName := explicitUPS
	if upsName == "" {
		if _, err := io.WriteString(conn, "LIST UPS\n"); err != nil {
			return "", nil, sanitizeProxyError(err)
		}
		var discovered string
		var sawBegin bool
		for {
			line, err := nutReadLine(br, lr, &lines)
			if err != nil {
				return "", nil, err
			}
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "ERR ") {
				return "", nil, nutParseServerError(line)
			}
			if line == "BEGIN LIST UPS" {
				sawBegin = true
				continue
			}
			if line == "END LIST UPS" {
				break
			}
			if discovered == "" && strings.HasPrefix(line, "UPS ") {
				if candidate, ok := nutParseUPSListLine(line); ok {
					valid, vErr := nutValidateUPSName(candidate)
					if vErr != nil {
						return "", nil, vErr
					}
					discovered = valid
				}
			}
		}
		if !sawBegin || discovered == "" {
			return "", nil, errors.New("No UPS found on this NUT server")
		}
		upsName = discovered
	}

	if _, err := io.WriteString(conn, "LIST VAR "+upsName+"\n"); err != nil {
		return "", nil, sanitizeProxyError(err)
	}

	vars := make(map[string]string)
	sawVarBegin := false
	for {
		line, err := nutReadLine(br, lr, &lines)
		if err != nil {
			return "", nil, err
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "ERR ") {
			return "", nil, nutParseServerError(line)
		}
		if line == "BEGIN LIST VAR "+upsName || strings.HasPrefix(line, "BEGIN LIST VAR ") {
			sawVarBegin = true
			continue
		}
		if line == "END LIST VAR "+upsName || strings.HasPrefix(line, "END LIST VAR ") {
			break
		}
		if strings.HasPrefix(line, "VAR ") {
			if pUPS, key, val, ok := nutParseVarLine(line); ok && pUPS == upsName {
				vars[key] = val
			}
		}
	}

	_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	_, _ = io.WriteString(conn, "LOGOUT\n")

	if !sawVarBegin && len(vars) == 0 {
		return "", nil, errors.New("NUT server returned an empty variable list")
	}
	return upsName, vars, nil
}

func nutReadLine(br *bufio.Reader, lr *io.LimitedReader, lines *int) (string, error) {
	line, err := br.ReadString('\n')
	if lr.N <= 0 {
		return "", errors.New("NUT server response exceeded 256 KiB limit")
	}
	if err != nil {
		if errors.Is(err, io.EOF) && len(line) > 0 {
			*lines++
			if *lines > nutMaxLines {
				return "", errors.New("NUT server response exceeded 500 line limit")
			}
			return strings.TrimRight(line, "\r\n"), nil
		}
		return "", sanitizeProxyError(err)
	}
	*lines++
	if *lines > nutMaxLines {
		return "", errors.New("NUT server response exceeded 500 line limit")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func nutParseServerError(line string) error {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "ERR"))
	fields := strings.Fields(rest)
	code := "UNKNOWN"
	if len(fields) > 0 {
		code = fields[0]
	}
	if code == "UNKNOWN-UPS" {
		return errors.New("NUT server error: UNKNOWN-UPS (UPS not found)")
	}
	return fmt.Errorf("NUT server error: %s", code)
}

func nutParseUPSListLine(line string) (string, bool) {
	if !strings.HasPrefix(line, "UPS ") {
		return "", false
	}
	rest := strings.TrimSpace(line[4:])
	if rest == "" {
		return "", false
	}
	token := rest
	if idx := strings.IndexAny(rest, " \t"); idx > 0 {
		token = rest[:idx]
	}
	token = nutUnquoteValue(token)
	return token, token != ""
}

func nutParseVarLine(line string) (string, string, string, bool) {
	if !strings.HasPrefix(line, "VAR ") {
		return "", "", "", false
	}
	rest := strings.TrimSpace(line[4:])
	sp1 := strings.IndexAny(rest, " \t")
	if sp1 <= 0 {
		return "", "", "", false
	}
	ups := rest[:sp1]
	rest = strings.TrimSpace(rest[sp1+1:])

	sp2 := strings.IndexAny(rest, " \t")
	if sp2 <= 0 {
		return "", "", "", false
	}
	key := rest[:sp2]
	rawVal := strings.TrimSpace(rest[sp2+1:])
	val := strings.TrimSpace(nutUnquoteValue(rawVal))
	return ups, key, val, true
}

func nutUnquoteValue(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	inner := s[1 : len(s)-1]
	var b strings.Builder
	b.Grow(len(inner))
	for i := 0; i < len(inner); i++ {
		if inner[i] == '\\' && i+1 < len(inner) {
			next := inner[i+1]
			if next == '"' || next == '\\' {
				b.WriteByte(next)
				i++
				continue
			}
		}
		b.WriteByte(inner[i])
	}
	return b.String()
}

func nutBuildPayload(upsName string, vars map[string]string, warnBattery int) map[string]any {
	statusRaw := strings.TrimSpace(vars["ups.status"])
	statusLabel := nutStatusLabel(statusRaw)

	metrics := []MetricItem{
		{Label: "Status", Value: statusLabel},
	}

	out := map[string]any{
		"ups":          upsName,
		"status":       statusRaw,
		"status_label": statusLabel,
		"warn_battery": warnBattery,
	}

	if v, ok := nutParseFloat(vars["battery.charge"]); ok {
		out["battery_charge"] = v
		metrics = append(metrics, MetricItem{Label: "Battery", Value: nutFormatFloat(v), Unit: "%"})
	}
	if v, ok := nutParseFloat(vars["ups.load"]); ok {
		out["load_percent"] = v
		metrics = append(metrics, MetricItem{Label: "Load", Value: nutFormatFloat(v), Unit: "%"})
	}
	if v, ok := nutParseFloat(vars["battery.runtime"]); ok && v >= 0 {
		rt := nutFormatRuntime(v)
		out["runtime_seconds"] = int(math.Round(v))
		out["runtime_formatted"] = rt
		metrics = append(metrics, MetricItem{Label: "Runtime", Value: rt})
	}
	if v, ok := nutParseFloat(vars["input.voltage"]); ok {
		out["input_voltage"] = v
		metrics = append(metrics, MetricItem{Label: "Input", Value: nutFormatFloat(v), Unit: "V"})
	}
	if v, ok := nutParseFloat(vars["output.voltage"]); ok {
		out["output_voltage"] = v
		metrics = append(metrics, MetricItem{Label: "Output", Value: nutFormatFloat(v), Unit: "V"})
	}
	if model := strings.TrimSpace(vars["ups.model"]); model != "" {
		out["model"] = model
	}
	if mfr := strings.TrimSpace(vars["ups.mfr"]); mfr != "" {
		out["manufacturer"] = mfr
	}

	out["metrics"] = metrics
	return out
}

func nutStatusLabel(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "Unknown"
	}
	flags := strings.Fields(strings.ToUpper(raw))
	has := func(target string) bool {
		for _, f := range flags {
			if f == target {
				return true
			}
		}
		return false
	}
	switch {
	case has("FSD"):
		return "Forced Shutdown"
	case has("LB"):
		return "Low Battery"
	case has("RB"):
		return "Replace Battery"
	case has("OB"):
		return "On Battery"
	case has("OL"):
		return "Online"
	default:
		return raw
	}
}

func nutParseFloat(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func nutFormatFloat(v float64) string {
	rounded := math.Round(v*10) / 10
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func nutFormatRuntime(seconds float64) string {
	totalSecs := int(math.Round(seconds))
	if totalSecs <= 0 {
		return "0m"
	}
	if totalSecs < 60 {
		return fmt.Sprintf("%ds", totalSecs)
	}
	mins := totalSecs / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if remMins == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh %dm", hours, remMins)
}

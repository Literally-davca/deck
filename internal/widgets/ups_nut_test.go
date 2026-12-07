package widgets

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deck/internal/config"
)

func startMockUPSD(t *testing.T, handler func(conn net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock upsd: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				handler(c)
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestUPSNutAutoDiscoveryAndVarParsing(t *testing.T) {
	var sawListUPS atomic.Bool
	var sawLogout atomic.Bool

	addr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			cmd := strings.TrimSpace(scanner.Text())
			switch {
			case cmd == "LIST UPS":
				sawListUPS.Store(true)
				_, _ = fmt.Fprint(conn,
					"BEGIN LIST UPS\n"+
						"UPS main-ups \"APC Back-UPS \\\"1500\\\"\"\n"+
						"UPS secondary \"Backup\"\n"+
						"END LIST UPS\n")
			case cmd == "LIST VAR main-ups":
				_, _ = fmt.Fprint(conn,
					"BEGIN LIST VAR main-ups\n"+
						"VAR main-ups ups.status \"OL CHRG\"\n"+
						"VAR main-ups battery.charge \"96\"\n"+
						"VAR main-ups ups.load \"24\"\n"+
						"VAR main-ups battery.runtime \"4500\"\n"+
						"VAR main-ups input.voltage \"231.4\"\n"+
						"VAR main-ups output.voltage \"230.0\"\n"+
						"VAR main-ups ups.model \"Back-UPS \\\"RS\\\" 1500G\"\n"+
						"VAR main-ups ups.mfr \"APC \"\n"+
						"END LIST VAR main-ups\n")
			case cmd == "LOGOUT":
				sawLogout.Store(true)
				_, _ = fmt.Fprint(conn, "OK Goodbye\n")
				return
			default:
				_, _ = fmt.Fprint(conn, "ERR INVALID-ARGUMENT\n")
				return
			}
		}
	})

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{
		Type:    "ups-nut",
		URL:     "nut://" + addr,
		Refresh: "15s",
	}

	res := svc.evalUPSNut(context.Background(), "main", "ups-tile", w, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if !sawListUPS.Load() {
		t.Fatal("expected LIST UPS auto-discovery command")
	}
	// The client does not wait for the goodbye, so the mock may still be reading it.
	for deadline := time.Now().Add(time.Second); !sawLogout.Load() && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if !sawLogout.Load() {
		t.Fatal("expected LOGOUT command")
	}

	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map payload, got %T", res.Data)
	}
	if data["ups"] != "main-ups" {
		t.Fatalf("ups = %v, want main-ups", data["ups"])
	}
	if data["status"] != "OL CHRG" || data["status_label"] != "Online" {
		t.Fatalf("unexpected status: %v / %v", data["status"], data["status_label"])
	}
	if data["battery_charge"] != 96.0 {
		t.Fatalf("battery_charge = %v, want 96", data["battery_charge"])
	}
	if data["load_percent"] != 24.0 {
		t.Fatalf("load_percent = %v, want 24", data["load_percent"])
	}
	if data["runtime_seconds"] != 4500 || data["runtime_formatted"] != "1h 15m" {
		t.Fatalf("unexpected runtime: %v / %v", data["runtime_seconds"], data["runtime_formatted"])
	}
	if data["input_voltage"] != 231.4 || data["output_voltage"] != 230.0 {
		t.Fatalf("unexpected voltages: in=%v out=%v", data["input_voltage"], data["output_voltage"])
	}
	if data["model"] != `Back-UPS "RS" 1500G` || data["manufacturer"] != "APC" {
		t.Fatalf("unexpected model/mfr: %v / %v", data["model"], data["manufacturer"])
	}
	if data["warn_battery"] != 20 {
		t.Fatalf("warn_battery = %v, want 20", data["warn_battery"])
	}
	metrics, ok := data["metrics"].([]MetricItem)
	if !ok || len(metrics) != 6 {
		t.Fatalf("expected 6 metrics, got %#v", data["metrics"])
	}
}

func TestUPSNutExplicitUPSAndMissingOptionalVars(t *testing.T) {
	var sawListUPS atomic.Bool

	addr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			cmd := strings.TrimSpace(scanner.Text())
			switch cmd {
			case "LIST UPS":
				sawListUPS.Store(true)
				_, _ = fmt.Fprint(conn, "BEGIN LIST UPS\nEND LIST UPS\n")
			case "LIST VAR rack_ups.1":
				_, _ = fmt.Fprint(conn,
					"BEGIN LIST VAR rack_ups.1\n"+
						"VAR rack_ups.1 ups.status \"OB LB\"\n"+
						"VAR rack_ups.1 battery.charge \"12\"\n"+
						"END LIST VAR rack_ups.1\n")
			case "LOGOUT":
				return
			}
		}
	})

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}

	svc := NewService(t.TempDir())
	w := &config.WidgetConfig{
		Type: "ups-nut",
		Options: map[string]any{
			"host":         host,
			"port":         port,
			"ups":          "rack_ups.1",
			"warn_battery": 25,
		},
	}

	res := svc.evalUPSNut(context.Background(), "main", "ups-explicit", w, true)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if sawListUPS.Load() {
		t.Fatal("did not expect LIST UPS when options.ups is specified")
	}

	data := res.Data.(map[string]any)
	if data["status_label"] != "Low Battery" {
		t.Fatalf("status_label = %v, want Low Battery", data["status_label"])
	}
	if data["warn_battery"] != 25 {
		t.Fatalf("warn_battery = %v, want 25", data["warn_battery"])
	}
	for _, omitted := range []string{"load_percent", "runtime_seconds", "runtime_formatted", "input_voltage", "output_voltage", "model", "manufacturer"} {
		if _, exists := data[omitted]; exists {
			t.Fatalf("expected optional field %q to be omitted, got %v", omitted, data[omitted])
		}
	}
	metrics := data["metrics"].([]MetricItem)
	if len(metrics) != 2 {
		t.Fatalf("expected only Status and Battery metrics when optional vars omitted, got %#v", metrics)
	}
}

func TestUPSNutTargetSchemesAndEmptyListUPS(t *testing.T) {
	addr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			if strings.TrimSpace(scanner.Text()) == "LIST UPS" {
				_, _ = fmt.Fprint(conn, "BEGIN LIST UPS\nEND LIST UPS\n")
				return
			}
		}
	})

	svc := NewService(t.TempDir())

	// tcp:// and bare host:port should reach the server and report empty LIST UPS cleanly.
	for _, rawURL := range []string{"tcp://" + addr, addr} {
		res := svc.evalUPSNut(context.Background(), "main", "ups-empty-"+rawURL, &config.WidgetConfig{
			Type: "ups-nut",
			URL:  rawURL,
		}, true)
		if !strings.Contains(res.Error, "No UPS found") {
			t.Fatalf("url %q: expected 'No UPS found' error, got %q", rawURL, res.Error)
		}
	}

	// Reject invalid schemes, empty targets, and bad ports without dialing.
	badConfigs := []*config.WidgetConfig{
		{Type: "ups-nut", URL: "http://ups.lan:3493"},
		{Type: "ups-nut", URL: "https://ups.lan:3493"},
		{Type: "ups-nut", URL: "file:///etc/passwd"},
		{Type: "ups-nut", URL: "nut://"},
		{Type: "ups-nut", URL: ":3493"},
		{Type: "ups-nut", URL: "ups.lan:99999"},
		{Type: "ups-nut", URL: ""},
		{Type: "ups-nut", Options: map[string]any{"host": "ups.lan", "port": "bad"}},
	}
	for i, cfg := range badConfigs {
		res := svc.evalUPSNut(context.Background(), "main", fmt.Sprintf("bad-%d", i), cfg, true)
		if res.Error == "" {
			t.Fatalf("case %d: expected target validation error, got nil", i)
		}
	}
}

func TestUPSNutRejectsUPSNameInjection(t *testing.T) {
	var dialed atomic.Bool
	addr := startMockUPSD(t, func(conn net.Conn) {
		dialed.Store(true)
	})

	svc := NewService(t.TempDir())
	injections := []string{
		"ups\nINSTCMD ups shutdown",
		"ups\r\nLIST VAR secret",
		"ups\n",
		"ups;whoami",
		"ups name",
		"../ups",
	}

	for i, badUPS := range injections {
		res := svc.evalUPSNut(context.Background(), "main", fmt.Sprintf("inj-%d", i), &config.WidgetConfig{
			Type:    "ups-nut",
			URL:     addr,
			Options: map[string]any{"ups": badUPS},
		}, true)
		if res.Error == "" {
			t.Fatalf("injection %q was not rejected", badUPS)
		}
	}
	if dialed.Load() {
		t.Fatal("server should never be dialed when UPS name fails validation")
	}

	// Also reject malicious UPS name returned by LIST UPS.
	maliciousAddr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			if strings.TrimSpace(scanner.Text()) == "LIST UPS" {
				_, _ = fmt.Fprint(conn, "BEGIN LIST UPS\nUPS \"bad;name\" \"Evil\"\nEND LIST UPS\n")
				return
			}
		}
	})
	res := svc.evalUPSNut(context.Background(), "main", "malicious-ups", &config.WidgetConfig{
		Type: "ups-nut",
		URL:  maliciousAddr,
	}, true)
	if !strings.Contains(res.Error, "invalid UPS name") {
		t.Fatalf("expected invalid UPS name error from malicious LIST UPS, got %q", res.Error)
	}
}

func TestUPSNutResponseByteAndLineCaps(t *testing.T) {
	// Case 1: Exceeds 256 KiB byte cap on a single giant line without newline.
	byteCapAddr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "LIST VAR ") {
				_, _ = fmt.Fprint(conn, "BEGIN LIST VAR ups\nVAR ups ups.model \"")
				chunk := strings.Repeat("A", 32*1024)
				for i := 0; i < 9; i++ {
					if _, err := fmt.Fprint(conn, chunk); err != nil {
						return
					}
				}
				return
			}
		}
	})

	svc := NewService(t.TempDir())
	res := svc.evalUPSNut(context.Background(), "main", "byte-cap", &config.WidgetConfig{
		Type:    "ups-nut",
		URL:     byteCapAddr,
		Options: map[string]any{"ups": "ups"},
	}, true)
	if !strings.Contains(res.Error, "256 KiB") {
		t.Fatalf("expected 256 KiB limit error, got %q", res.Error)
	}

	// Case 2: Exceeds 500 line cap.
	lineCapAddr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "LIST VAR ") {
				_, _ = fmt.Fprint(conn, "BEGIN LIST VAR ups\n")
				for i := 0; i < 510; i++ {
					if _, err := fmt.Fprintf(conn, "VAR ups extra.v%d \"1\"\n", i); err != nil {
						return
					}
				}
				_, _ = fmt.Fprint(conn, "END LIST VAR ups\n")
				return
			}
		}
	})

	res2 := svc.evalUPSNut(context.Background(), "main", "line-cap", &config.WidgetConfig{
		Type:    "ups-nut",
		URL:     lineCapAddr,
		Options: map[string]any{"ups": "ups"},
	}, true)
	if !strings.Contains(res2.Error, "500 line") {
		t.Fatalf("expected 500 line limit error, got %q", res2.Error)
	}
}

func TestUPSNutSanitizesNetworkErrorsAndHandlesServerErr(t *testing.T) {
	// Bind and immediately close a listener to get a guaranteed refused local port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	svc := NewService(t.TempDir())
	res := svc.evalUPSNut(context.Background(), "main", "dial-err", &config.WidgetConfig{
		Type: "ups-nut",
		URL:  closedAddr,
	}, true)
	if res.Error == "" {
		t.Fatal("expected dial error")
	}
	if strings.Contains(res.Error, "127.0.0.1") {
		t.Fatalf("expected sanitized error without IP, got %q", res.Error)
	}
	if !strings.Contains(res.Error, "upstream") {
		t.Fatalf("expected sanitizeProxyError message, got %q", res.Error)
	}

	// Server ERR UNKNOWN-UPS handling.
	errAddr := startMockUPSD(t, func(conn net.Conn) {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "LIST VAR ") {
				_, _ = fmt.Fprint(conn, "ERR UNKNOWN-UPS\n")
				return
			}
		}
	})
	resErr := svc.evalUPSNut(context.Background(), "main", "unknown-ups", &config.WidgetConfig{
		Type:    "ups-nut",
		URL:     errAddr,
		Options: map[string]any{"ups": "missing"},
	}, true)
	if !strings.Contains(resErr.Error, "UNKNOWN-UPS") {
		t.Fatalf("expected UNKNOWN-UPS error, got %q", resErr.Error)
	}
}

package scraper

import (
	"strings"
	"testing"
)

func TestMetaTubeClientLoggingAndProxyMasking(t *testing.T) {
	c, err := NewMetaTubeClient(MetaTubeConfig{
		Enabled:  true,
		ProxyURL: "http://user:secretpass@127.0.0.1:7890",
	})
	if err != nil {
		t.Fatalf("NewMetaTubeClient: %v", err)
	}

	logs := c.ListLogs(50, "")
	if len(logs) == 0 {
		t.Fatalf("expected config log entry")
	}
	if strings.Contains(logs[0].Message, "secretpass") {
		t.Fatalf("proxy password leaked in log: %s", logs[0].Message)
	}

	c.appendLog("error", "search", "SONE-979", "JavBus", 0, "status 403")
	errLogs := c.ListLogs(50, "error")
	if len(errLogs) != 1 || errLogs[0].Provider != "JavBus" {
		t.Fatalf("expected 1 filtered error log, got %+v", errLogs)
	}

	c.ClearLogs()
	if got := c.ListLogs(50, ""); len(got) != 0 {
		t.Fatalf("expected logs cleared, got %+v", got)
	}
}

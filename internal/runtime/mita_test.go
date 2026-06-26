package runtime

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/ssw-cloud/v2mieru/internal/conf"
	panel "github.com/ssw-cloud/v2mieru/internal/panel"
)

func TestMitaTunnelOpenLogsAccessAndOnlineIP(t *testing.T) {
	server := NewMita(&panel.NodeInfo{
		Id:           5,
		ServerPort:   443,
		PushInterval: time.Minute,
	}, []panel.UserInfo{
		{Id: 7, Uuid: "user-1"},
	}, nil, conf.RuntimeConfig{
		WorkingDir:     t.TempDir(),
		UserNameSource: "uuid",
		PasswordSource: "uuid",
		MitaService:    "mita",
	})

	var out bytes.Buffer
	previousOutput := log.StandardLogger().Out
	previousFormatter := log.StandardLogger().Formatter
	defer func() {
		log.SetOutput(previousOutput)
		log.SetFormatter(previousFormatter)
	}()
	log.SetOutput(&out)
	log.SetFormatter(&log.TextFormatter{DisableTimestamp: true, DisableQuote: true})

	server.handleEventLine(`{"type":"open","user":"user-1","ip":"1.2.3.4","host":"github.com:443","target":"140.82.114.4:443"}`)
	text := out.String()
	for _, needle := range []string{
		"from 1.2.3.4",
		"|accepted| tcp:github.com:443",
		"target:140.82.114.4:443",
		"user_id:7",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("expected access log to contain %q, got %q", needle, text)
		}
	}

	online := server.GetOnlineDevice()
	if len(online) != 1 || online[0].UID != 7 || online[0].IP != "1.2.3.4" {
		t.Fatalf("unexpected online user state: %+v", online)
	}

	out.Reset()
	server.handleEventLine(`{"type":"close","user":"user-1","ip":"1.2.3.4","host":"github.com:443","target":"140.82.114.4:443","upload":100,"download":200}`)
	if out.Len() != 0 {
		t.Fatalf("close event should not emit access log, got %q", out.String())
	}
}

func TestExtractMitaEventPayload(t *testing.T) {
	payload := `{"type":"open","user":"user-1"}`
	line := "2026-06-26 info V2MIERU_EVENT " + payload
	got, ok := extractMitaEventPayload(line)
	if !ok || got != payload {
		t.Fatalf("extractMitaEventPayload() = %q, %v", got, ok)
	}
}

func TestBinaryContains(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin")
	body := append(bytes.Repeat([]byte("x"), 128*1024-4), []byte("V2MIERU_EVENT ")...)
	if err := os.WriteFile(path, append(body, []byte("tail")...), 0600); err != nil {
		t.Fatal(err)
	}
	ok, err := binaryContains(path, []byte("V2MIERU_EVENT "))
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected binaryContains() to find marker")
	}

	ok, err = binaryContains(path, []byte("missing"))
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected binaryContains() to miss absent marker")
	}
}

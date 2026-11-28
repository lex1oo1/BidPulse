package service_test

import (
	"context"
	"net/netip"
	"testing"

	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/memory"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	"github.com/google/uuid"
)

func TestIsDisallowedIP(t *testing.T) {
	disallowed := []string{
		"0.0.0.1",
		"10.0.0.1",
		"100.64.0.1",
		"100.100.100.200",
		"127.0.0.1",
		"169.254.169.254",
		"172.16.5.4",
		"192.0.0.1",
		"192.168.1.1",
		"198.18.0.1",
		"224.0.0.1",
		"255.255.255.255",
		"::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"64:ff9b::1",
		"fc00::1",
		"fe80::1",
		"ff02::1",
	}
	for _, raw := range disallowed {
		addr := netip.MustParseAddr(raw)
		if !service.IsDisallowedIP(addr) {
			t.Errorf("expected %s to be disallowed", raw)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"2606:4700:4700::1111",
	}
	for _, raw := range allowed {
		addr := netip.MustParseAddr(raw)
		if service.IsDisallowedIP(addr) {
			t.Errorf("expected %s to be allowed", raw)
		}
	}
}

func TestValidateWebhookURLAndPreferences(t *testing.T) {
	badURLs := []string{
		"",
		"http://webhooks.example.com/hook",
		"https://user:pass@webhooks.example.com/hook",
		"https://localhost/hook",
		"https://metadata.google.internal/computeMetadata/v1/",
		"https://127.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data/",
		"https://100.64.0.5/hook",
		"https://webhooks.example.com:8443/hook",
	}
	for _, raw := range badURLs {
		if _, err := service.ValidateWebhookURL(raw, false); err == nil {
			t.Errorf("expected ValidateWebhookURL(%q, false) to fail", raw)
		}
	}

	if _, err := service.ValidateWebhookURL("https://webhooks.example.com/bidpulse", false); err != nil {
		t.Fatalf("expected valid public HTTPS webhook URL, got %v", err)
	}
	if _, err := service.ValidateWebhookURL("https://127.0.0.1:8443/hook", true); err != nil {
		t.Fatalf("expected allowLocal=true to permit loopback webhook in dev/test, got %v", err)
	}

	store := memory.NewStore()
	notifSvc := service.NewNotificationService(store, []byte("0123456789abcdef0123456789abcdef"))
	bad := "https://169.254.169.254/latest/meta-data/"
	if _, err := notifSvc.UpdatePreferences(context.Background(), uuid.New(), nil, &bad, false, nil); err == nil {
		t.Fatal("expected UpdatePreferences to reject private/metadata webhook URL")
	}
}

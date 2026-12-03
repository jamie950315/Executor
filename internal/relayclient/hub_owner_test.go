package relayclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jamie950315/executor/internal/config"
	"github.com/jamie950315/executor/internal/relay"
	"github.com/jamie950315/executor/internal/secrets"
)

func TestRelayOnlyDeviceDoesNotInvokeGenericHostLifecycle(t *testing.T) {
	path, cfg, values := relayFixture(t)
	cfg.RelayOnly = true
	cfg.Domain = ""
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000000, 0)
	called := false
	adapter, err := NewAdapter(AdapterOptions{ConfigPath: path, Now: func() time.Time { return now }, LifecycleFactory: func(string) (Lifecycle, error) { called = true; return nil, errors.New("unexpected lifecycle") }})
	if err != nil {
		t.Fatal(err)
	}
	grant := signGrantForTest(t, values, cfg, "owner", "browser", now)
	_, err = adapter.HandleRequest(context.Background(), "kill", "control.kill", callArgumentsForTest(t, grant, "owner", "browser", map[string]any{}))
	if err == nil || called {
		t.Fatal("relay-only device invoked generic service lifecycle")
	}
}

func TestOwnerCanDelegateAndRevokeHubWithoutRecoveryKeyStorage(t *testing.T) {
	path, cfg, values := relayFixture(t)
	if err := relay.WithHubStateLock(cfg.StateDir, func() error { return nil }); err != nil {
		t.Fatalf("state lock preflight: %v", err)
	}
	now := time.Unix(1700000000, 0)
	hub, err := relay.GenerateDeviceIdentity()
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := relay.HubKeyID(hub.PublicJWK())
	recorder := &recordingDispatcher{}
	adapter, err := NewAdapter(AdapterOptions{ConfigPath: path, Now: func() time.Time { return now }, DispatcherFactory: func(config.Config, secrets.Values) Dispatcher { return recorder }})
	if err != nil {
		t.Fatal(err)
	}
	ownerGrant := signGrantForTest(t, values, cfg, "owner", "browser", now)
	input := map[string]any{"hub_id": "pi5", "public_key": hub.PublicJWK(), "expires_in_seconds": 3600}
	args := callArgumentsForTest(t, ownerGrant, "owner", "browser", input)
	result, err := adapter.HandleRequest(context.Background(), "delegate", "hub.delegate", args)
	if err != nil {
		t.Fatalf("owner delegation failed: %v", err)
	}
	var output struct {
		Grant   string `json:"grant"`
		Version uint64 `json:"delegation_version"`
	}
	if json.Unmarshal(result.Payload, &output) != nil || output.Version != 1 {
		t.Fatal("invalid delegation result")
	}
	stored, err := os.ReadFile(filepath.Join(cfg.StateDir, "hub-delegations.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{ownerGrant, output.Grant, values.RecoveryKey} {
		if secret != "" && strings.Contains(string(stored), secret) {
			t.Fatal("delegation state leaked credential")
		}
	}
	device, _ := relay.ParseDeviceIdentity(values.RelayPrivateJWK)
	if _, err := relay.VerifyHubGrant(device.PublicJWK(), output.Grant, relay.HubGrantExpectation{DeviceID: cfg.UnifiedDashboard.DeviceID, HubID: "pi5", HubKeyID: keyID, Generation: values.Generation, DelegationVersion: 1, Now: now}); err != nil {
		t.Fatal(err)
	}
	proof, err := relay.SignHubRequest(hub, relay.HubRequest{Version: 1, DeviceID: cfg.UnifiedDashboard.DeviceID, HubID: "pi5", CallerID: "caller", RequestID: "call-1", Method: "filesystem_read", Input: []byte(`{"path":"fixture"}`), Grant: output.Grant, IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Minute).Unix(), Nonce: "nonce-1"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(proof)
	if _, err := adapter.HandleRequest(context.Background(), "call-1", "hub.call", raw); err != nil {
		t.Fatal(err)
	}
	selfDelegate := proof.Request
	selfDelegate.RequestID = "self-delegate"
	selfDelegate.Nonce = "nonce-self"
	selfDelegate.Method = "hub.delegate"
	selfProof, err := relay.SignHubRequest(hub, selfDelegate)
	if err != nil {
		t.Fatal(err)
	}
	selfRaw, _ := json.Marshal(selfProof)
	if _, err := adapter.HandleRequest(context.Background(), "self-delegate", "hub.call", selfRaw); err == nil || len(recorder.calls) != 1 {
		t.Fatal("Hub delegated itself using its machine grant")
	}
	revoked, err := adapter.HandleRequest(context.Background(), "revoke", "hub.revoke", callArgumentsForTest(t, ownerGrant, "owner", "browser", map[string]any{"hub_id": "pi5"}))
	if err != nil || len(revoked.Payload) == 0 {
		t.Fatal("owner revocation failed")
	}
	proof.Request.RequestID = "call-2"
	proof.Request.Nonce = "nonce-2"
	proof, err = relay.SignHubRequest(hub, proof.Request)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(proof)
	if _, err := adapter.HandleRequest(context.Background(), "call-2", "hub.call", raw); err == nil || len(recorder.calls) != 1 {
		t.Fatal("revoked Hub executed")
	}
	result, err = adapter.HandleRequest(context.Background(), "delegate-again", "hub.delegate", args)
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(result.Payload, &output) != nil || output.Version != 3 {
		t.Fatal("delegation version did not increase monotonically")
	}
}

func TestAccessAuthenticatedOwnerControlsDeviceAndSlidingRenewsHubGrant(t *testing.T) {
	path, cfg, values := relayFixture(t)
	currentTime := time.Unix(1700000000, 0)
	hub, err := relay.GenerateDeviceIdentity()
	if err != nil {
		t.Fatal(err)
	}
	keyID, _ := relay.HubKeyID(hub.PublicJWK())
	recorder := &recordingDispatcher{}
	adapter, err := NewAdapter(AdapterOptions{
		ConfigPath:        path,
		Now:               func() time.Time { return currentTime },
		DispatcherFactory: func(config.Config, secrets.Values) Dispatcher { return recorder },
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Access-authenticated owner without unlock grant or browser_id controls device directly.
	accessOnlyArgs, _ := json.Marshal(map[string]any{
		"authorization": map[string]any{"access_subject": "owner@example.com"},
		"input":         map[string]any{"action": "summary"},
	})
	if _, err := adapter.HandleRequest(context.Background(), "status-1", "device_status", accessOnlyArgs); err != nil {
		t.Fatalf("access-authenticated owner call rejected: %v", err)
	}
	// Missing access_subject is still rejected.
	noAccessArgs, _ := json.Marshal(map[string]any{
		"authorization": map[string]any{"access_subject": ""},
		"input":         map[string]any{"action": "summary"},
	})
	if _, err := adapter.HandleRequest(context.Background(), "status-2", "device_status", noAccessArgs); !errors.Is(err, ErrRequestUnauthorized) {
		t.Fatalf("empty access_subject error = %v, want ErrRequestUnauthorized", err)
	}

	// 2. Owner delegates Hub without Recovery Key or unlock grant; default TTL is 90 days.
	delegateArgs, _ := json.Marshal(map[string]any{
		"authorization": map[string]any{"access_subject": "owner@example.com"},
		"input":         map[string]any{"hub_id": "pi5", "public_key": hub.PublicJWK()},
	})
	res, err := adapter.HandleRequest(context.Background(), "del-1", "hub.delegate", delegateArgs)
	if err != nil {
		t.Fatalf("hub.delegate without unlock grant failed: %v", err)
	}
	var delegated struct {
		Grant     string `json:"grant"`
		Version   uint64 `json:"delegation_version"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(res.Payload, &delegated); err != nil {
		t.Fatal(err)
	}
	if delegated.ExpiresAt != currentTime.Add(90*24*time.Hour).Unix() {
		t.Fatalf("expires_at = %d, want %d (90d)", delegated.ExpiresAt, currentTime.Add(90*24*time.Hour).Unix())
	}

	// 3. Advance 10 days: hub.renew renews grant to now + 90d keeping delegation_version=1.
	currentTime = currentTime.Add(10 * 24 * time.Hour)
	renewInput, _ := json.Marshal(map[string]any{"hub_id": "pi5", "grant": delegated.Grant})
	renewRes, err := adapter.HandleRequest(context.Background(), "renew-1", "hub.renew", renewInput)
	if err != nil {
		t.Fatalf("hub.renew failed: %v", err)
	}
	var renewed struct {
		Grant     string `json:"grant"`
		Version   uint64 `json:"delegation_version"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(renewRes.Payload, &renewed); err != nil {
		t.Fatal(err)
	}
	if renewed.Version != 1 || renewed.ExpiresAt != currentTime.Add(90*24*time.Hour).Unix() || renewed.Grant == delegated.Grant {
		t.Fatalf("unexpected renewed grant: version=%d expires=%d", renewed.Version, renewed.ExpiresAt)
	}
	device, _ := relay.ParseDeviceIdentity(values.RelayPrivateJWK)
	if _, err := relay.VerifyHubGrant(device.PublicJWK(), renewed.Grant, relay.HubGrantExpectation{
		DeviceID: cfg.UnifiedDashboard.DeviceID, HubID: "pi5", HubKeyID: keyID,
		Generation: values.Generation, DelegationVersion: 1, Now: currentTime.Add(89 * 24 * time.Hour),
	}); err != nil {
		t.Fatalf("renewed grant failed verification at +89d: %v", err)
	}

	// 4. Advance >90 days without use: expired grant cannot be used or renewed.
	currentTime = currentTime.Add(90*24*time.Hour + time.Second)
	expiredRenewInput, _ := json.Marshal(map[string]any{"hub_id": "pi5", "grant": renewed.Grant})
	if _, err := adapter.HandleRequest(context.Background(), "renew-expired", "hub.renew", expiredRenewInput); !errors.Is(err, ErrRequestUnauthorized) {
		t.Fatalf("expired grant renewal error = %v, want ErrRequestUnauthorized", err)
	}

	// 5. One-click re-enable via hub.delegate works without Recovery Key; Kill revokes it.
	reEnableRes, err := adapter.HandleRequest(context.Background(), "del-2", "hub.delegate", delegateArgs)
	if err != nil {
		t.Fatalf("re-enable hub.delegate failed: %v", err)
	}
	var reEnabled struct {
		Grant   string `json:"grant"`
		Version uint64 `json:"delegation_version"`
	}
	if err := json.Unmarshal(reEnableRes.Payload, &reEnabled); err != nil || reEnabled.Version != 2 {
		t.Fatalf("unexpected re-enabled delegation: %+v err=%v", reEnabled, err)
	}
	if _, err := secrets.Rotate(cfg.StateDir); err != nil {
		t.Fatal(err)
	}
	postKillRenew, _ := json.Marshal(map[string]any{"hub_id": "pi5", "grant": reEnabled.Grant})
	if _, err := adapter.HandleRequest(context.Background(), "renew-post-kill", "hub.renew", postKillRenew); !errors.Is(err, ErrRequestUnauthorized) {
		t.Fatalf("post-kill renewal error = %v, want ErrRequestUnauthorized", err)
	}
}

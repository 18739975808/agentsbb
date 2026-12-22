package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	obsmetrics "github.com/multica-ai/multica/server/internal/metrics"
	"github.com/multica-ai/multica/server/internal/testutil"
	dto "github.com/prometheus/client_model/go"
)

type clawAppInitSnapshot struct {
	counts      map[string]float64
	histCounts  map[string]uint64
	rateLimited float64
}

func clawAppInitMetricsSnapshot(t *testing.T, m *obsmetrics.BusinessMetrics) clawAppInitSnapshot {
	t.Helper()
	fams := obsmetrics.GatherForTest(t, m)
	snap := clawAppInitSnapshot{counts: map[string]float64{}, histCounts: map[string]uint64{}}
	counter := fams["multica_claw_app_session_init_total"]
	if counter == nil {
		t.Fatal("multica_claw_app_session_init_total not registered")
	}
	for _, mtr := range counter.GetMetric() {
		snap.counts[clawAppMetricLabel(mtr, "result")] = mtr.GetCounter().GetValue()
	}
	hist := fams["multica_claw_app_session_init_duration_seconds"]
	if hist == nil {
		t.Fatal("multica_claw_app_session_init_duration_seconds not registered")
	}
	for _, mtr := range hist.GetMetric() {
		snap.histCounts[clawAppMetricLabel(mtr, "result")] = mtr.GetHistogram().GetSampleCount()
	}
	rl := fams["multica_claw_app_session_init_rate_limited_total"]
	if rl == nil || len(rl.GetMetric()) != 1 {
		t.Fatal("multica_claw_app_session_init_rate_limited_total not registered")
	}
	snap.rateLimited = rl.GetMetric()[0].GetCounter().GetValue()
	return snap
}

func clawAppMetricLabel(m *dto.Metric, name string) string {
	for _, l := range m.GetLabel() {
		if l.GetName() == name {
			return l.GetValue()
		}
	}
	return ""
}

func captureClawAppLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func checkClawAppLog(t *testing.T, label, log string, want []string, forbid []string) {
	t.Helper()
	for _, sub := range want {
		if !strings.Contains(log, sub) {
			t.Fatalf("%s: log missing %q: %s", label, sub, log)
		}
	}
	for _, sub := range forbid {
		if strings.Contains(log, sub) {
			t.Fatalf("%s: log must not contain %q: %s", label, sub, log)
		}
	}
}

func TestClawAppInitSessionMetricsAndLogsOnErrorPaths(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test fixture not initialised (database unavailable)")
	}
	logs := captureClawAppLogs(t)
	h := *testHandler
	h.Metrics = obsmetrics.NewBusinessMetrics()
	h.RongCloudInstall = nil
	h.ClawAppLimiter = nil
	appID := "test-claw-a4"
	disabledApp := "test-claw-a4-off"
	rateApp := "test-claw-a4-rate"
	secret := clawAppTestSecret
	seedClawAppClient(t, appID, secret, "active", 0)
	seedClawAppClient(t, disabledApp, secret, "disabled", 0)
	seedClawAppClient(t, rateApp, secret, "active", 1)

	// 401: missing headers (body carries a sentinel externalUserId).
	extSentinel := "ext-sentinel-auth-" + time.Now().Format("150405.000000000")
	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession,
		testutil.JSONRequest(http.MethodPost, "/api/claw/app/session/init", map[string]string{"externalUserId": extSentinel})).
		Want(http.StatusUnauthorized)
	checkClawAppLog(t, "auth missing headers", logs.String(),
		[]string{"result=unauthorized", "status=401", "code=401", "durationMs="},
		[]string{extSentinel})

	// 401: wrong secret; secret and externalUserId must never be logged.
	wrongSecret := "wrong-secret-sentinel"
	extWrong := "ext-sentinel-wrong-" + time.Now().Format("150405.000000000")
	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(appID, wrongSecret, map[string]string{"externalUserId": extWrong})).
		Want(http.StatusUnauthorized)
	checkClawAppLog(t, "auth wrong secret", logs.String(),
		[]string{"appId=" + appID, "result=unauthorized", "status=401", "code=401", "durationMs="},
		[]string{wrongSecret, extWrong})

	// 403: disabled app (status checked before secret).
	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(disabledApp, secret, map[string]string{"externalUserId": extWrong})).
		Want(http.StatusForbidden)
	checkClawAppLog(t, "disabled app", logs.String(),
		[]string{"appId=" + disabledApp, "result=forbidden", "status=403", "code=403", "durationMs="},
		[]string{secret, extWrong})

	// 400: blank externalUserId.
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(appID, secret, map[string]string{"externalUserId": "   "})).
		Want(http.StatusBadRequest)

	// 403: disabled user, logged without externalUserId/full userId/token/secret.
	extDisabled := "ext-sentinel-disabled-" + time.Now().Format("150405.000000000")
	cleanupClawAppIdentity(t, appID, extDisabled)
	if _, err := h.clawAppEnsureUser(context.Background(), appID, extDisabled, "", ""); err != nil {
		t.Fatalf("seed disabled user: %v", err)
	}
	disabledUserID := clawAppUserID(appID, extDisabled)
	dbfx.Exec(t, `UPDATE claw_im_users SET status='disabled' WHERE user_id=$1`, disabledUserID)
	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(appID, secret, map[string]string{"externalUserId": extDisabled})).
		Want(http.StatusForbidden)
	checkClawAppLog(t, "disabled user", logs.String(),
		[]string{"appId=" + appID, "result=forbidden", "status=403", "code=403", "durationMs="},
		[]string{extDisabled, disabledUserID, secret})

	// 500: mint failure (no RongCloud configured), logged without identifiers.
	extMintFail := "ext-sentinel-mintfail-" + time.Now().Format("150405.000000000")
	cleanupClawAppIdentity(t, appID, extMintFail)
	mintFailUserID := clawAppUserID(appID, extMintFail)
	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(appID, secret, map[string]string{"externalUserId": extMintFail})).
		Want(http.StatusInternalServerError)
	checkClawAppLog(t, "mint failure", logs.String(),
		[]string{"appId=" + appID, "result=server_error", "status=500", "code=500", "durationMs="},
		[]string{extMintFail, mintFailUserID, secret})

	// 429: rate limited; first malformed request consumed the bucket (400).
	fixed := time.Unix(1_700_000_000, 0)
	limiter := newClawAppRateLimiter()
	limiter.now = func() time.Time { return fixed }
	h.ClawAppLimiter = limiter
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(rateApp, secret, `{`)).Want(http.StatusBadRequest)
	extRate := "ext-sentinel-rate-" + time.Now().Format("150405.000000000")
	cleanupClawAppIdentity(t, rateApp, extRate)
	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(rateApp, secret, map[string]string{"externalUserId": extRate})).
		Want(http.StatusTooManyRequests)
	checkClawAppLog(t, "rate limited", logs.String(),
		[]string{"appId=" + rateApp, "result=rate_limited", "status=429", "code=429", "durationMs="},
		[]string{extRate, secret})

	snap := clawAppInitMetricsSnapshot(t, h.Metrics)
	wantCounts := map[string]float64{
		obsmetrics.ClawAppInitResultCreated:      0,
		obsmetrics.ClawAppInitResultExisting:     0,
		obsmetrics.ClawAppInitResultBadRequest:   2,
		obsmetrics.ClawAppInitResultUnauthorized: 2,
		obsmetrics.ClawAppInitResultForbidden:    2,
		obsmetrics.ClawAppInitResultRateLimited:  1,
		obsmetrics.ClawAppInitResultServerError:  1,
	}
	for result, want := range wantCounts {
		if got := snap.counts[result]; got != want {
			t.Errorf("counter result=%s = %v, want %v", result, got, want)
		}
		if got := snap.histCounts[result]; got != uint64(want) {
			t.Errorf("histogram result=%s samples = %d, want %d", result, got, uint64(want))
		}
	}
	if snap.rateLimited != 1 {
		t.Errorf("rate_limited separate counter = %v, want 1", snap.rateLimited)
	}
}

func TestClawAppInitSessionSuccessMetricsAndNoInfoLog(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("handler test fixture not initialised (database unavailable)")
	}
	logs := captureClawAppLogs(t)
	h := *testHandler
	h.Metrics = obsmetrics.NewBusinessMetrics()
	fake := startFakeRongCloud(t, "tok-a4-ok")
	wireTestRongCloudInstall(t, &h, "test-rong-key", "test-rong-secret")
	appID := "test-claw-a4-ok"
	secret := clawAppTestSecret
	seedClawAppClient(t, appID, secret, "active", 0)
	externalID := "ext-a4-ok-" + time.Now().Format("150405.000000000")
	cleanupClawAppIdentity(t, appID, externalID)

	logs.Reset()
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(appID, secret, map[string]string{"externalUserId": externalID})).
		Want(http.StatusOK)
	testutil.Call(t, h.ClawAppInitSession, clawAppInitRequest(appID, secret, map[string]string{"externalUserId": externalID})).
		Want(http.StatusOK)
	if logs.Len() != 0 {
		t.Fatalf("success path must not write info logs, got: %s", logs.String())
	}
	if got := fake.callCount(); got != 1 {
		t.Fatalf("mint calls = %d, want 1", got)
	}

	snap := clawAppInitMetricsSnapshot(t, h.Metrics)
	if snap.counts[obsmetrics.ClawAppInitResultCreated] != 1 {
		t.Errorf("created count = %v, want 1", snap.counts[obsmetrics.ClawAppInitResultCreated])
	}
	if snap.counts[obsmetrics.ClawAppInitResultExisting] != 1 {
		t.Errorf("existing count = %v, want 1", snap.counts[obsmetrics.ClawAppInitResultExisting])
	}
	if snap.histCounts[obsmetrics.ClawAppInitResultCreated] != 1 || snap.histCounts[obsmetrics.ClawAppInitResultExisting] != 1 {
		t.Errorf("histogram samples = %v, want created=1 existing=1", snap.histCounts)
	}
	if snap.rateLimited != 0 {
		t.Errorf("rate_limited counter = %v, want 0", snap.rateLimited)
	}
}

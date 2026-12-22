package metrics_test

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/metrics"
)

const (
	clawAppInitCounterMetric     = "multica_claw_app_session_init_total"
	clawAppInitDurationMetric    = "multica_claw_app_session_init_duration_seconds"
	clawAppInitRateLimitedMetric = "multica_claw_app_session_init_rate_limited_total"
)

// TestClawAppInitPrewarmsEverySeries asserts every closed-enum result exists
// at zero for both the counter and the latency histogram, and the dedicated
// rate-limit counter is registered.
func TestClawAppInitPrewarmsEverySeries(t *testing.T) {
	t.Parallel()

	m := metrics.NewBusinessMetrics()
	fams := metrics.GatherForTest(t, m)

	counter := fams[clawAppInitCounterMetric]
	if counter == nil {
		t.Fatalf("%s not registered", clawAppInitCounterMetric)
	}
	hist := fams[clawAppInitDurationMetric]
	if hist == nil {
		t.Fatalf("%s not registered", clawAppInitDurationMetric)
	}
	if fams[clawAppInitRateLimitedMetric] == nil {
		t.Fatalf("%s not registered", clawAppInitRateLimitedMetric)
	}

	want := map[string]struct{}{}
	for _, result := range metrics.AllClawAppInitResults() {
		want[result] = struct{}{}
	}
	for _, mtr := range counter.GetMetric() {
		delete(want, labelPair(mtr, "result"))
	}
	if len(want) > 0 {
		missing := make([]string, 0, len(want))
		for k := range want {
			missing = append(missing, k)
		}
		sort.Strings(missing)
		t.Errorf("counter prewarm missed series: %s", strings.Join(missing, ", "))
	}

	want = map[string]struct{}{}
	for _, result := range metrics.AllClawAppInitResults() {
		want[result] = struct{}{}
	}
	for _, mtr := range hist.GetMetric() {
		delete(want, labelPair(mtr, "result"))
		if mtr.GetHistogram().GetSampleCount() != 0 {
			t.Errorf("prewarmed histogram %q has samples, want 0", labelPair(mtr, "result"))
		}
	}
	if len(want) > 0 {
		missing := make([]string, 0, len(want))
		for k := range want {
			missing = append(missing, k)
		}
		sort.Strings(missing)
		t.Errorf("histogram prewarm missed series: %s", strings.Join(missing, ", "))
	}

	if got := fams[clawAppInitRateLimitedMetric].GetMetric(); len(got) != 1 || got[0].GetCounter().GetValue() != 0 {
		t.Errorf("rate-limited counter should be present at 0, got %+v", got)
	}
}

func TestRecordClawAppInitNormalizesLabelsAndRateLimited(t *testing.T) {
	t.Parallel()

	m := metrics.NewBusinessMetrics()
	m.RecordClawAppInit(metrics.ClawAppInitResultCreated, 25*time.Millisecond)
	m.RecordClawAppInit(metrics.ClawAppInitResultCreated, 50*time.Millisecond)
	m.RecordClawAppInit(metrics.ClawAppInitResultRateLimited, 100*time.Millisecond)
	m.RecordClawAppInit("  NOT_A_RESULT  ", time.Millisecond)

	fams := metrics.GatherForTest(t, m)
	counts := map[string]float64{}
	for _, mtr := range fams[clawAppInitCounterMetric].GetMetric() {
		counts[labelPair(mtr, "result")] = mtr.GetCounter().GetValue()
	}
	for result, want := range map[string]float64{
		metrics.ClawAppInitResultCreated:     2,
		metrics.ClawAppInitResultRateLimited: 1,
		metrics.ClawAppInitResultServerError: 1,
	} {
		if got := counts[result]; got != want {
			t.Errorf("%s = %v, want %v", result, got, want)
		}
	}
	var total float64
	for _, v := range counts {
		total += v
	}
	if total != 4 {
		t.Errorf("total samples = %v, want 4 (unknown result must reuse server_error)", total)
	}

	histCounts := map[string]uint64{}
	for _, mtr := range fams[clawAppInitDurationMetric].GetMetric() {
		histCounts[labelPair(mtr, "result")] = mtr.GetHistogram().GetSampleCount()
	}
	if histCounts[metrics.ClawAppInitResultCreated] != 2 {
		t.Errorf("created histogram samples = %d, want 2", histCounts[metrics.ClawAppInitResultCreated])
	}
	if histCounts[metrics.ClawAppInitResultRateLimited] != 1 {
		t.Errorf("rate_limited histogram samples = %d, want 1", histCounts[metrics.ClawAppInitResultRateLimited])
	}
	if histCounts[metrics.ClawAppInitResultServerError] != 1 {
		t.Errorf("server_error histogram samples = %d, want 1", histCounts[metrics.ClawAppInitResultServerError])
	}

	rl := fams[clawAppInitRateLimitedMetric].GetMetric()
	if len(rl) != 1 || rl[0].GetCounter().GetValue() != 1 {
		t.Errorf("rate-limited counter = %+v, want 1", rl)
	}
}

func TestRecordClawAppInitNilReceiverIsSafe(t *testing.T) {
	var m *metrics.BusinessMetrics
	m.RecordClawAppInit(metrics.ClawAppInitResultCreated, time.Second)
}

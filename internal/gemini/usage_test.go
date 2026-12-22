package gemini

import (
	"errors"
	"testing"
	"time"
)

func TestParseUsage(t *testing.T) {
	page := `<script>x("{\"rpcs\":{\"getUsageInfo\":{\"subscriptionTier\":\"TIER1\",\"pools\":[` +
		`{\"poolType\":\"GXU_FIVE_HOURLY\",\"percentageUsed\":0.27,\"remainingCredits\":\"1753\",\"gxu\":{\"windowRefreshesAt\":\"2026-12-22T23:07:38.483508Z\"}},` +
		`{\"poolType\":\"BOUNDED_CAP_DAILY\",\"percentageUsed\":0.0,\"remainingCredits\":\"20\",\"gxu\":null},` +
		`{\"poolType\":\"GXU_WEEKLY\",\"percentageUsed\":0.19162296,\"remainingCredits\":\"39112\",\"gxu\":{\"windowRefreshesAt\":\"2026-12-26T04:07:38.483556Z\"}}],` +
		`\"useOverageAiCredits\":false}}}")</script>`
	u, err := parseUsage([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	if u.FiveHour.Used != 0.27 || u.Weekly.Used != 0.19162296 {
		t.Errorf("used = %v / %v", u.FiveHour.Used, u.Weekly.Used)
	}
	if want := time.Date(2026, 12, 26, 4, 7, 38, 483556000, time.UTC); !u.Weekly.ResetsAt.Equal(want) {
		t.Errorf("weekly resets at %v, want %v", u.Weekly.ResetsAt, want)
	}

	fresh := `{\"poolType\":\"GXU_FIVE_HOURLY\",\"percentageUsed\":0,\"remainingCredits\":\"2400\",\"gxu\":null},{\"poolType\":\"GXU_WEEKLY\",\"percentageUsed\":1,\"gxu\":null}`
	if u, err = parseUsage([]byte(fresh)); err != nil || u.FiveHour.Used != 0 || u.Weekly.Used != 1 || !u.FiveHour.ResetsAt.IsZero() {
		t.Errorf("window without a reset time: %+v, %v", u, err)
	}

	if _, err := parseUsage([]byte("<html>Sign in</html>")); !errors.Is(err, ErrNoUsage) {
		t.Errorf("signed-out page: %v, want ErrNoUsage", err)
	}
}

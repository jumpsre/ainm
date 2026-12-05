package view

import (
	"fmt"
	"time"
)

// Clock formats a duration as hh:mm:ss (hours keep growing past 24).
func Clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

// Ago says how long ago at was, against now: "刚刚", "n 分钟前", "n 小时前",
// "n 天前".
func Ago(at, now time.Time) Text {
	d := since(at, now)
	switch {
	case d < time.Minute:
		return T("time.ago.now")
	case d < time.Hour:
		return TA("time.ago.minutes", "n", int(d/time.Minute))
	case d < 48*time.Hour:
		return TA("time.ago.hours", "n", int(d/time.Hour))
	}
	return TA("time.ago.days", "n", int(d/(24*time.Hour)))
}

// Remaining says how long is left until at: minutes under an hour, hours
// under two days, days beyond; "已到期" when it has passed. Partial units
// round down, except that anything left shows at least 1.
func Remaining(at, now time.Time) Text {
	d := at.Sub(now)
	switch {
	case d <= 0:
		return T("time.left.none")
	case d < time.Hour:
		return TA("time.left.minutes", "n", max(1, int(d/time.Minute)))
	case d < 48*time.Hour:
		return TA("time.left.hours", "n", int(d/time.Hour))
	}
	return TA("time.left.days", "n", int(d/(24*time.Hour)))
}

// Rate formats bytes per second with binary units: "0 B/s", "512 B/s",
// "1.2 KB/s", "8.4 MB/s".
func Rate(bytesPerSecond int64) string { return Bytes(bytesPerSecond) + "/s" }

// Bytes formats a byte count with binary units and one decimal from KB on.
func Bytes(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		v /= 1024
		if v < 1024 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
	}
	return ""
}

// Millis formats a delay as whole milliseconds ("86").
func Millis(d time.Duration) string { return fmt.Sprintf("%d", d.Milliseconds()) }

// Seconds formats a step duration with one decimal ("0.2").
func Seconds(d time.Duration) string { return fmt.Sprintf("%.1f", d.Seconds()) }

// TimeOfDay formats hh:mm in the local time zone; WithSeconds hh:mm:ss.
func TimeOfDay(t time.Time) string { return t.Local().Format("15:04") }

// WithSeconds formats hh:mm:ss in the local time zone.
func WithSeconds(t time.Time) string { return t.Local().Format("15:04:05") }

// DateTime formats "2006-01-02 15:04" in the local time zone.
func DateTime(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// Date formats "2006-01-02" in the local time zone.
func Date(t time.Time) string { return t.Local().Format("2006-01-02") }

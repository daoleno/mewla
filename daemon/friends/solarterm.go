package friends

import (
	"math"
	"time"
)

// solarTerms are the 24 terms of the Chinese solar calendar from the March
// equinox on, 15 degrees of the sun's longitude apart.
var solarTerms = [24]string{
	"春分", "清明", "谷雨", "立夏", "小满", "芒种", "夏至", "小暑", "大暑", "立秋", "处暑", "白露",
	"秋分", "寒露", "霜降", "立冬", "小雪", "大雪", "冬至", "小寒", "大寒", "立春", "雨水", "惊蛰",
}

var chinaTime = time.FixedZone("CST", 8*60*60)

// SolarTerm is the solar term that begins on t's calendar day in China, or
// "". A series that keeps the calendar needs the real day: the dates move by
// a day from year to year, and a model misremembers them.
func SolarTerm(t time.Time) string {
	year, month, day := t.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, chinaTime)
	before, after := int(sunLongitude(start)/15), int(sunLongitude(start.AddDate(0, 0, 1))/15)
	if before == after {
		return ""
	}
	return solarTerms[after%24]
}

// sunLongitude is the sun's apparent longitude in degrees (Meeus, Astronomical
// Algorithms, chapter 25, low accuracy: 0.01 degrees, about 15 minutes).
func sunLongitude(t time.Time) float64 {
	rad := math.Pi / 180
	// 69 seconds is about how far clock time is behind the uniform time used.
	c := (float64(t.Unix()+69)/86400 + 2440587.5 - 2451545) / 36525
	mean := 280.46646 + 36000.76983*c + 0.0003032*c*c
	anomaly := (357.52911 + 35999.05029*c - 0.0001537*c*c) * rad
	center := (1.914602-0.004817*c-0.000014*c*c)*math.Sin(anomaly) + (0.019993-0.000101*c)*math.Sin(2*anomaly) + 0.000289*math.Sin(3*anomaly)
	apparent := math.Mod(mean+center-0.00569-0.00478*math.Sin((125.04-1934.136*c)*rad), 360)
	if apparent < 0 {
		apparent += 360
	}
	return apparent
}

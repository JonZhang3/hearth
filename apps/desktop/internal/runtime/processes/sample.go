// Package processes samples OS identities and cumulative resource usage without
// exposing process command-line arguments or environment variables to the UI.
package processes

import (
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Sample preserves the OS creation identity separately from application clocks.
type Sample struct {
	PID           int      `json:"pid"`
	ParentPID     int      `json:"parentPid"`
	RendererToken string   `json:"-"`
	StartedAt     string   `json:"startedAt"`
	Name          string   `json:"name"`
	CPUMs         *float64 `json:"cpuMs"`
	Memory        *float64 `json:"memory"`
}

var cpuPattern = regexp.MustCompile(`^(?:(\d+)-)?(?:(\d+):)?(\d+):(\d+(?:\.\d+)?)$`)
var metricPattern = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
var decimalPattern = regexp.MustCompile(`^\d+$`)
var unixPattern = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\S+)\s+(\S+)\s+(\w{3}\s+\w{3}\s+\d+\s+\d{2}:\d{2}:\d{2}\s+\d{4})\s+(.+?)\s*$`)

// ParseCPUTime accepts the original ps cumulative CPU syntax, including days.
func ParseCPUTime(value string) *float64 {
	match := cpuPattern.FindStringSubmatch(value)
	if match == nil {
		return nil
	}
	values := make([]float64, 4)
	for i := range values {
		if match[i+1] != "" {
			values[i], _ = strconv.ParseFloat(match[i+1], 64)
		}
	}
	if values[3] >= 60 {
		return nil
	}
	result := (((values[0]*24+values[1])*60+values[2])*60 + values[3]) * 1000
	if math.IsInf(result, 0) || math.IsNaN(result) {
		return nil
	}
	return &result
}
func metric(value string, multiplier float64) *float64 {
	if !metricPattern.MatchString(value) {
		return nil
	}
	number, err := strconv.ParseFloat(value, 64)
	number *= multiplier
	if err != nil || math.IsInf(number, 0) || math.IsNaN(number) || number < 0 {
		return nil
	}
	return &number
}
func processName(value string) string {
	value = strings.ReplaceAll(value, "\\", "/")
	// path.Base differs from Node basename for an empty string and trailing slash.
	value = strings.TrimRight(value, "/")
	if value != "" {
		value = path.Base(value)
	}
	value = strings.Map(func(r rune) rune {
		if r <= 31 || r == 127 {
			return ' '
		}
		return r
	}, value)
	units := utf16.Encode([]rune(value))
	if len(units) > 128 {
		units = units[:128]
	}
	return string(utf16.Decode(units))
}
func pid(value string, positive bool) (int, bool) {
	if !decimalPattern.MatchString(value) {
		return 0, false
	}
	number, err := strconv.ParseUint(value, 10, 53)
	if err != nil || number > 9007199254740991 || (positive && number == 0) {
		return 0, false
	}
	return int(number), true
}

func ParseUnix(output string) []Sample {
	rows := []Sample{}
	for _, line := range strings.Split(output, "\n") {
		match := unixPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		id, ok := pid(match[1], true)
		if !ok {
			continue
		}
		parent, ok := pid(match[2], false)
		if !ok {
			continue
		}
		rows = append(rows, Sample{PID: id, ParentPID: parent, StartedAt: strings.Join(strings.Fields(match[5]), " "), Name: processName(match[6]), CPUMs: ParseCPUTime(match[3]), Memory: metric(match[4], 1024)})
	}
	return rows
}
func ParseWindows(output string) []Sample {
	rows := []Sample{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 7 {
			continue
		}
		id, ok := pid(fields[0], true)
		if !ok {
			continue
		}
		parent, ok := pid(fields[1], false)
		if !ok || !decimalPattern.MatchString(fields[5]) || fields[6] == "" {
			continue
		}
		kernel, user := metric(fields[3], .0001), metric(fields[4], .0001)
		var cpu *float64
		if kernel != nil && user != nil {
			sum := *kernel + *user
			cpu = &sum
		}
		row := Sample{PID: id, ParentPID: parent, StartedAt: fields[5], Name: processName(fields[6]), CPUMs: cpu, Memory: metric(fields[2], 1)}
		if len(fields) == 8 && strings.EqualFold(row.Name, "hearth-cef.exe") {
			row.RendererToken = fields[7]
		}
		rows = append(rows, row)
	}
	return rows
}
func ParseLinuxStat(stat string, ticksPerSecond, pageSize float64) *Sample {
	open, close := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 1 || close < open || ticksPerSecond <= 0 || pageSize <= 0 {
		return nil
	}
	id, ok := pid(strings.TrimSpace(stat[:open]), true)
	if !ok {
		return nil
	}
	fields := strings.Fields(stat[close+1:])
	if len(fields) < 20 {
		return nil
	}
	parent, ok := pid(fields[1], false)
	if !ok || !decimalPattern.MatchString(fields[19]) {
		return nil
	}
	user, kernel := metric(fields[11], 1), metric(fields[12], 1)
	var cpu, memory *float64
	if user != nil && kernel != nil {
		sum := (*user + *kernel) * 1000 / ticksPerSecond
		cpu = &sum
	}
	if len(fields) > 21 {
		memory = metric(fields[21], pageSize)
	}
	return &Sample{PID: id, ParentPID: parent, StartedAt: fields[19], Name: processName(stat[open+1 : close]), CPUMs: cpu, Memory: memory}
}

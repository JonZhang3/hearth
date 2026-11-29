package runtime

import (
	"encoding/json"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

var maintenanceVersionPattern = regexp.MustCompile(`[0-9]+(?:\.[0-9]+){1,3}`)
var maintenanceNumberPattern = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// NormalizeProviderMaintenanceVersion mirrors CLI version extraction, including
// the original four-component limit and exclusion of prerelease suffixes.
func NormalizeProviderMaintenanceVersion(value *string) *string {
	if value == nil {
		return nil
	}
	match := maintenanceVersionPattern.FindString(*value)
	if match == "" {
		return nil
	}
	return &match
}
func maintenanceVersionNumber(value string) float64 {
	value = strings.Trim(value, skillTokenWhitespace)
	if value == "" {
		return 0
	}
	if value == "Infinity" || value == "+Infinity" {
		return math.Inf(1)
	}
	if value == "-Infinity" {
		return math.Inf(-1)
	}
	if len(value) > 2 && value[0] == '0' {
		base := 0
		switch value[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			n, ok := new(big.Int).SetString(value[2:], base)
			if !ok || strings.ContainsAny(value[2:], "+-_") {
				return math.NaN()
			}
			f, _ := new(big.Float).SetInt(n).Float64()
			return f
		}
	}
	if !maintenanceNumberPattern.MatchString(value) {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(value, 64)
	return f
}
func compareMaintenanceVersions(left, right string) float64 {
	l, r := strings.Split(left, "."), strings.Split(right, ".")
	for i := 0; i < max(len(l), len(r)); i++ {
		var a, b float64
		if i < len(l) {
			a = maintenanceVersionNumber(l[i])
		}
		if i < len(r) {
			b = maintenanceVersionNumber(r[i])
		}
		if difference := a - b; difference != 0 {
			return difference
		}
	}
	return 0
}

// ProviderMaintenanceFingerprint deliberately differs from model-catalog
// identity: install ownership includes enabled state but excludes Chat args.
func ProviderMaintenanceFingerprint(config c.ProviderInstanceConfig) (string, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	v, err := c.ParseProviderInstanceConfig(raw)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteByte('[')
	appendPluginJSONString(&out, v.Kind)
	out.WriteByte(',')
	appendPluginJSONString(&out, v.BinaryPath)
	for _, value := range []*string{v.HomePath, v.ShadowHomePath, v.AgentDir} {
		out.WriteByte(',')
		if value == nil {
			out.WriteString("null")
		} else {
			appendPluginJSONString(&out, *value)
		}
	}
	out.WriteString(",{")

	bindings, err := providerOrderedBindings(v.EnvironmentVariables)
	if err != nil {
		return "", err
	}
	for i, b := range bindings {
		if i > 0 {
			out.WriteByte(',')
		}
		appendPluginJSONString(&out, b.TargetName)
		out.WriteByte(':')
		appendPluginJSONString(&out, b.SourceName)
	}
	out.WriteString("},")
	out.WriteString(strconv.FormatBool(v.Enabled))
	out.WriteByte(']')
	return out.String(), nil
}

// ProviderMaintenanceDiscoveryView is captured by the discovery owner. Method
// is its public projection, never an executable command or authorization token.
// Cache expiry controls refresh scheduling, not whether info can display it.
type ProviderMaintenanceDiscoveryView struct {
	Fingerprint    string
	CurrentVersion *string
	Method         *c.ProviderMaintenanceMethod
	LatestVersion  *string
}

// ProviderMaintenanceInfoProjection exposes only discovery matching the current
// install identity; it does not authorize or execute any maintenance command.
func ProviderMaintenanceInfoProjection(config c.ProviderInstanceConfig, currentVersion *string, discovery *ProviderMaintenanceDiscoveryView, checking bool) (*c.ProviderMaintenanceInfo, error) {
	fingerprint, err := ProviderMaintenanceFingerprint(config)
	if err != nil {
		return nil, err
	}
	current := NormalizeProviderMaintenanceVersion(currentVersion)
	sameVersion := func(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	if discovery != nil && (discovery.Fingerprint != fingerprint || !sameVersion(discovery.CurrentVersion, current)) {
		discovery = nil
	}
	info := c.ProviderMaintenanceInfo{Methods: []c.ProviderMaintenanceMethod{}, Checking: checking}
	if discovery != nil {
		info.LatestVersion = discovery.LatestVersion
	}
	if current != nil {
		if discovery != nil && discovery.Method != nil {
			info.Methods = append(info.Methods, *discovery.Method)
		}
	} else {
		info.Methods = []c.ProviderMaintenanceMethod{{ID: "install-npm-global", Label: "npm", PackageManager: "npm", Actions: []string{"install"}, Direct: true}, {ID: "install-bun-global", Label: "Bun", PackageManager: "bun", Actions: []string{"install"}, Direct: true}}
	}
	info.UpdateAvailable = current != nil && info.LatestVersion != nil && compareMaintenanceVersions(*info.LatestVersion, *current) > 0
	raw, err := json.Marshal(info)
	if err != nil {
		return nil, err
	}
	return c.ParseProviderMaintenanceInfo(raw)
}

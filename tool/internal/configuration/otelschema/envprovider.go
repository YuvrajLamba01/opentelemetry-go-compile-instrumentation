// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package otelschema provides the OpenTelemetry declarative configuration YAML
// schema and parser derived from go.opentelemetry.io/contrib/otelconf/x@v0.27.0
// without importing OpenTelemetry SDK packages.
package otelschema

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otelc/tool/ex"
	"go.yaml.in/yaml/v3"
)

const (
	validationPattern = `^[a-zA-Z_][a-zA-Z0-9_]*$`
	envVarSubmatchLen = 2
	dollarPairDivisor = 2
)

// ParseYAML parses a YAML configuration file into an OpenTelemetryConfiguration.
func ParseYAML(file []byte) (*OpenTelemetryConfiguration, error) {
	file, err := replaceEnvVars(file)
	if err != nil {
		return nil, err
	}
	var cfg OpenTelemetryConfiguration
	err = yaml.Unmarshal(file, &cfg)
	if err != nil {
		return nil, err
	}

	return &cfg, nil
}

func replaceEnvVars(input []byte) ([]byte, error) {
	// Match env-var expressions first so dollar runs immediately preceding `{...}`
	// are handled by expandEnvMatch instead of being collapsed prematurely.
	// Standalone runs of `$$...` outside env-var expressions are unescaped once here
	// (preventing double-unescaping inside default values).
	tokenRegexp := regexp.MustCompile(`([$]*)\{([a-zA-Z_][a-zA-Z0-9_]*-?[^}]*)\}|([$]{2,})`)
	validationRegexp := regexp.MustCompile(validationPattern)

	var err error
	out := tokenRegexp.ReplaceAllFunc(input, func(s []byte) []byte {
		match := tokenRegexp.FindSubmatch(s)
		if len(match[3]) > 0 {
			n := len(match[3])
			return bytes.Repeat([]byte("$"), n/dollarPairDivisor+n%dollarPairDivisor)
		}
		data, matchErr := expandEnvMatch(match, validationRegexp)
		if matchErr != nil {
			err = matchErr
		}
		return data
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func expandEnvMatch(match [][]byte, validationRegexp *regexp.Regexp) ([]byte, error) {
	dollarSigns := match[1]
	halfDollars := dollarSigns[0 : len(dollarSigns)/dollarPairDivisor]

	if len(match) > envVarSubmatchLen && len(dollarSigns)%dollarPairDivisor == 1 {
		data, err := replaceEnvVar(string(match[2]), validationRegexp)
		if err != nil {
			return nil, err
		}
		if len(dollarSigns) > 1 {
			data = append(halfDollars, data...)
		}
		return data, nil
	}

	_, def := parseEnvVar(string(match[2]))
	if !def.valid || !strings.Contains(def.data, "$") {
		return fmt.Appendf(halfDollars, "{%s}", match[2]), nil
	}
	data, err := replaceEnvVars(append(match[2], byte('}')))
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(halfDollars, "{%s", data), nil
}

func replaceEnvVar(in string, validationRegexp *regexp.Regexp) ([]byte, error) {
	envVarName, def := parseEnvVar(in)
	if strings.Contains(envVarName, ":") {
		return nil, ex.Newf("invalid environment variable name: %s", envVarName)
	}
	if !validationRegexp.MatchString(envVarName) {
		return nil, ex.Newf("invalid environment variable name: %s", envVarName)
	}

	val := os.Getenv(envVarName)
	if val == "" && def.valid {
		val = strings.ReplaceAll(def.data, "$$", "$")
	}
	if val == "" {
		return nil, nil
	}

	out := []byte(val)
	if err := checkRawConfType(out); err != nil {
		return nil, ex.Wrapf(err, "invalid value type")
	}

	return out, nil
}

type defaultValue struct {
	data  string
	valid bool
}

func parseEnvVar(in string) (string, defaultValue) {
	in = strings.TrimPrefix(in, "env:")
	const sep = ":-"
	if before, after, ok := strings.Cut(in, sep); ok {
		return before, defaultValue{data: after, valid: true}
	}
	return in, defaultValue{}
}

func checkRawConfType(val []byte) error {
	var rawConf any
	err := yaml.Unmarshal(val, &rawConf)
	if err != nil {
		return err
	}

	switch rawConf.(type) {
	case int, int32, int64, float32, float64, bool, string, time.Time:
		return nil
	default:
		return ex.Newf(
			"unsupported type=%T for retrieved config,"+
				" ensure that values are wrapped in quotes", rawConf,
		)
	}
}

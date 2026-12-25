// Package validate provides small structural validation helpers used by
// application services. Full configuration documents are validated by the
// configuration engine; these helpers cover scalar field checks so services
// can return actionable validation errors with property paths.
package validate

import (
	"regexp"
	"strings"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

// StableKey validates a stable configuration key (snake_case, lowercase).
func StableKey(path, value string) error {
	if !keyPattern.MatchString(value) {
		return apperrors.Validation("%s must be a lowercase snake_case key of 2-64 characters (got %q)", path, value).OnField(path)
	}
	return nil
}

// RequiredString validates that a string property is present and bounded.
func RequiredString(path, value string, maxLen int) error {
	if strings.TrimSpace(value) == "" {
		return apperrors.Validation("%s is required", path).OnField(path)
	}
	if maxLen > 0 && len(value) > maxLen {
		return apperrors.Validation("%s must be at most %d characters", path, maxLen).OnField(path)
	}
	return nil
}

// OneOf validates that value is one of the allowed values.
func OneOf(path, value string, allowed ...string) error {
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}
	return apperrors.Validation("%s must be one of [%s] (got %q)", path, strings.Join(allowed, ", "), value).OnField(path)
}

// MaxDepth guards against unbounded recursive configuration structures (29.4).
func MaxDepth(path string, depth, max int) error {
	if depth > max {
		return apperrors.ConfigurationInvalid("%s exceeds maximum nesting depth of %d", path, max)
	}
	return nil
}

// Package matcher provides the annotation-based reload decision API. Given a
// changed resource and a workload's annotations, Matcher reports whether the
// workload should be reloaded. It is workload-type agnostic and safe to import
// from outside this module.
package matcher

import (
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/stakater/Reloader/pkg/config"
)

// MatchResult contains the result of checking if a workload should be reloaded.
type MatchResult struct {
	ShouldReload bool
	AutoReload   bool
	Reason       string
	// Errors holds non-fatal problems found while evaluating the annotations, such as
	// an unparseable regex in a reload annotation. The match still resolves, but the
	// caller should report these so a typo is not silently ignored.
	Errors []error
}

// Matcher determines whether a workload should be reloaded based on annotations.
type Matcher struct {
	cfg *config.Config
}

// NewMatcher creates a new Matcher with the given configuration.
func NewMatcher(cfg *config.Config) *Matcher {
	return &Matcher{cfg: cfg}
}

// MatchInput contains all the information needed to determine if a reload should occur.
type MatchInput struct {
	ResourceName        string
	ResourceNamespace   string
	ResourceType        ResourceType
	ResourceAnnotations map[string]string
	WorkloadNamespace   string
	WorkloadAnnotations map[string]string
	PodAnnotations      map[string]string
}

// isSameNamespace reports whether the workload and the resource share a namespace.
func (i MatchInput) isSameNamespace() bool {
	return i.WorkloadNamespace == "" || i.WorkloadNamespace == i.ResourceNamespace
}

// ShouldReload determines if a workload should be reloaded based on its annotations.
func (m *Matcher) ShouldReload(input MatchInput) MatchResult {
	if m.isResourceIgnored(input.ResourceAnnotations) {
		return MatchResult{
			ShouldReload: false,
			Reason:       "resource has ignore annotation",
		}
	}

	if !input.isSameNamespace() && !m.allowsNamespace(input) {
		return MatchResult{
			ShouldReload: false,
			Reason:       "resource does not allow the workload's namespace",
		}
	}

	annotations := m.selectAnnotations(input)

	if m.isResourceExcluded(input, annotations) {
		return MatchResult{
			ShouldReload: false,
			Reason:       "resource is in exclude list",
		}
	}

	matchesExplicit, regexErrors := m.matchesExplicitAnnotation(input, annotations)

	result := m.classify(input, annotations, matchesExplicit)
	result.Errors = regexErrors
	return result
}

// classify picks the reload reason once the explicit annotation has been evaluated.
// It never sets Errors; ShouldReload attaches those on the single return path.
func (m *Matcher) classify(input MatchInput, annotations map[string]string, matchesExplicit bool) MatchResult {
	switch {
	case matchesExplicit:
		return MatchResult{
			ShouldReload: true,
			Reason:       "matches explicit reload annotation",
		}
	case !input.isSameNamespace():
		// auto, search and auto-reload-all describe resources the workload uses, which
		// are always in its own namespace. Only an explicit reference may cross.
		return MatchResult{
			ShouldReload: false,
			Reason:       "no explicit cross-namespace reference",
		}
	case m.matchesSearchPattern(input.ResourceAnnotations, annotations):
		return MatchResult{
			ShouldReload: true,
			AutoReload:   true,
			Reason:       "matches search/match pattern",
		}
	case m.matchesAutoAnnotation(input.ResourceType, annotations):
		return MatchResult{
			ShouldReload: true,
			AutoReload:   true,
			Reason:       "auto annotation enabled",
		}
	case m.matchesAutoReloadAll(input.ResourceType, annotations):
		return MatchResult{
			ShouldReload: true,
			AutoReload:   true,
			Reason:       "auto-reload-all enabled",
		}
	default:
		return MatchResult{
			ShouldReload: false,
			Reason:       "no matching annotations",
		}
	}
}

func (m *Matcher) isResourceIgnored(resourceAnnotations map[string]string) bool {
	if resourceAnnotations == nil {
		return false
	}
	return resourceAnnotations[m.cfg.Annotations.Ignore] == "true"
}

// allowsNamespace reports whether the changed resource lets workloads in the workload's
// namespace reference it. The value is a comma-separated list of namespace names, or
// "*" for all. Only ConfigMaps and Secrets can be referenced from another namespace.
func (m *Matcher) allowsNamespace(input MatchInput) bool {
	if !input.ResourceType.supportsCrossNamespace() {
		return false
	}
	for _, allowed := range strings.Split(input.ResourceAnnotations[m.cfg.Annotations.AllowedNamespaces], ",") {
		allowed = strings.TrimSpace(allowed)
		if allowed == "*" || allowed == input.WorkloadNamespace {
			return true
		}
	}
	return false
}

func (m *Matcher) selectAnnotations(input MatchInput) map[string]string {
	if m.hasRelevantAnnotations(input.WorkloadAnnotations, input.ResourceType) {
		return input.WorkloadAnnotations
	}
	if m.hasRelevantAnnotations(input.PodAnnotations, input.ResourceType) {
		return input.PodAnnotations
	}
	return input.WorkloadAnnotations
}

func (m *Matcher) hasRelevantAnnotations(annotations map[string]string, resourceType ResourceType) bool {
	if annotations == nil {
		return false
	}

	explicitAnn := m.getExplicitAnnotation(resourceType)
	if _, ok := annotations[explicitAnn]; ok {
		return true
	}

	if _, ok := annotations[m.cfg.Annotations.Search]; ok {
		return true
	}

	if _, ok := annotations[m.cfg.Annotations.Auto]; ok {
		return true
	}

	typedAutoAnn := m.getTypedAutoAnnotation(resourceType)
	if _, ok := annotations[typedAutoAnn]; ok {
		return true
	}

	return false
}

// resolveReference interprets one entry of a reload or exclude annotation. It returns
// the name part of the entry and whether the entry refers to the namespace of the
// changed resource. A bare entry refers to the workload's own namespace; a
// "namespace/name" entry refers to the given namespace.
func (m *Matcher) resolveReference(entry string, input MatchInput) (name string, applies bool) {
	if input.ResourceType.supportsCrossNamespace() {
		// The namespace must be a literal name, so that a regex containing a slash,
		// such as "[^/]+-config", is still read as a bare name pattern.
		namespace, rest, found := strings.Cut(entry, "/")
		if found && rest != "" && len(validation.IsDNS1123Label(namespace)) == 0 {
			return rest, namespace == input.ResourceNamespace
		}
	}
	return entry, input.isSameNamespace()
}

func (m *Matcher) isResourceExcluded(input MatchInput, annotations map[string]string) bool {
	if annotations == nil {
		return false
	}

	var excludeAnn string
	switch input.ResourceType {
	case ResourceTypeConfigMap:
		excludeAnn = m.cfg.Annotations.ConfigmapExclude
	case ResourceTypeSecret:
		excludeAnn = m.cfg.Annotations.SecretExclude
	case ResourceTypeSecretProviderClass:
		excludeAnn = m.cfg.Annotations.SecretProviderClassExclude
	}

	excludeList, ok := annotations[excludeAnn]
	if !ok || excludeList == "" {
		return false
	}

	for _, excluded := range strings.Split(excludeList, ",") {
		name, applies := m.resolveReference(strings.TrimSpace(excluded), input)
		if applies && name == input.ResourceName {
			return true
		}
	}

	return false
}

// matchesExplicitAnnotation reports whether the resource name matches one of the
// patterns listed in the workload's reload annotation. A pattern that is not a valid
// regex falls back to an exact name comparison and is reported through the returned
// errors. Every pattern for the resource's namespace is evaluated even once one has
// matched, so an invalid pattern is reported wherever it sits in the list rather than
// only when it happens to be reached.
func (m *Matcher) matchesExplicitAnnotation(input MatchInput, annotations map[string]string) (bool, []error) {
	if annotations == nil {
		return false, nil
	}

	explicitAnn := m.getExplicitAnnotation(input.ResourceType)
	annotationValue, ok := annotations[explicitAnn]
	if !ok || annotationValue == "" {
		return false, nil
	}

	var (
		matched     bool
		regexErrors []error
	)
	for _, value := range strings.Split(annotationValue, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		pattern, applies := m.resolveReference(value, input)
		if !applies {
			continue
		}
		re, err := regexp.Compile("^" + pattern + "$")
		if err != nil {
			regexErrors = append(
				regexErrors,
				fmt.Errorf(
					"invalid regex %q in reload annotation %q, falling back to an exact name comparison: %w",
					value, explicitAnn, err,
				),
			)
			matched = matched || pattern == input.ResourceName
			continue
		}
		matched = matched || re.MatchString(input.ResourceName)
	}

	return matched, regexErrors
}

func (m *Matcher) matchesSearchPattern(resourceAnnotations, workloadAnnotations map[string]string) bool {
	if workloadAnnotations == nil || resourceAnnotations == nil {
		return false
	}

	searchValue, ok := workloadAnnotations[m.cfg.Annotations.Search]
	if !ok || searchValue != "true" {
		return false
	}

	matchValue, ok := resourceAnnotations[m.cfg.Annotations.Match]
	return ok && matchValue == "true"
}

func (m *Matcher) matchesAutoAnnotation(resourceType ResourceType, annotations map[string]string) bool {
	if annotations == nil {
		return false
	}

	if annotations[m.cfg.Annotations.Auto] == "true" {
		return true
	}

	typedAutoAnn := m.getTypedAutoAnnotation(resourceType)
	return annotations[typedAutoAnn] == "true"
}

func (m *Matcher) matchesAutoReloadAll(resourceType ResourceType, annotations map[string]string) bool {
	if !m.cfg.AutoReloadAll {
		return false
	}

	if annotations != nil {
		if annotations[m.cfg.Annotations.Auto] == "false" {
			return false
		}
		typedAutoAnn := m.getTypedAutoAnnotation(resourceType)
		if annotations[typedAutoAnn] == "false" {
			return false
		}
	}

	return true
}

func (m *Matcher) getExplicitAnnotation(resourceType ResourceType) string {
	switch resourceType {
	case ResourceTypeConfigMap:
		return m.cfg.Annotations.ConfigmapReload
	case ResourceTypeSecret:
		return m.cfg.Annotations.SecretReload
	case ResourceTypeSecretProviderClass:
		return m.cfg.Annotations.SecretProviderClassReload
	default:
		return ""
	}
}

func (m *Matcher) getTypedAutoAnnotation(resourceType ResourceType) string {
	switch resourceType {
	case ResourceTypeConfigMap:
		return m.cfg.Annotations.ConfigmapAuto
	case ResourceTypeSecret:
		return m.cfg.Annotations.SecretAuto
	case ResourceTypeSecretProviderClass:
		return m.cfg.Annotations.SecretProviderClassAuto
	default:
		return ""
	}
}

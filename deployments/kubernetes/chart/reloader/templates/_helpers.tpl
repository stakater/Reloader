{{/* vim: set filetype=mustache: */}}
{{/*
Expand the name of the chart.
*/}}

{{- define "reloader-name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" | lower -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
*/}}
{{- define "reloader-fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "reloader-chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "reloader-match-labels.chart" -}}
app: {{ template "reloader-fullname" . }}
release: {{ .Release.Name | quote }}
{{- end -}}

{{/*
Merge label maps into YAML "key: value" lines without duplicate keys.
Later maps override earlier ones. Values are rendered through tpl (root context) and quoted; keys are sorted.
Input (dict):
  context: the root context (.) used for tpl
  base:    optional map of labels with the lowest precedence (used as is, no tpl)
  labels:  optional list of label maps (may contain nil/empty), lowest to highest precedence
*/}}
{{- define "reloader-merge-labels" -}}
{{- $ctx := .context -}}
{{- $merged := dict -}}
{{- with get . "base" -}}
{{- $merged = mergeOverwrite $merged (deepCopy .) -}}
{{- end -}}
{{- range (get . "labels" | default (list)) -}}
{{- with . -}}
{{- $merged = mergeOverwrite $merged (tpl (toYaml .) $ctx | fromYaml) -}}
{{- end -}}
{{- end -}}
{{- $lines := list -}}
{{- range $key, $value := $merged -}}
{{- $lines = append $lines (printf "%s: %s" $key (ternary "" (toString $value) (kindIs "invalid" $value) | quote)) -}}
{{- end -}}
{{- join "\n" $lines -}}
{{- end -}}

{{/*
Pod selector labels: app, release and reloader.matchLabels (matchLabels wins).
Used for the Deployment spec.selector, the NetworkPolicy podSelector and enforced on the pod template.
Input: the root context (.)
*/}}
{{- define "reloader-pod-selector-labels.chart" -}}
{{- include "reloader-merge-labels" (dict "context" . "base" (include "reloader-match-labels.chart" . | fromYaml) "labels" (list .Values.reloader.matchLabels)) -}}
{{- end -}}

{{/*
Common labels for an object. Precedence, lowest to highest: chart defaults < the given label maps.
Input (dict):
  context:  the root context (.)
  labels:   optional list of label maps, lowest to highest precedence
  selector: optional bool; when true the pod selector labels are enforced and a conflicting
            user value fails the render (pod template labels)
*/}}
{{- define "reloader-labels.chart" -}}
{{- $ctx := .context -}}
{{- $chart := printf "%s-%s" $ctx.Chart.Name ($ctx.Chart.Version | replace "+" "_") -}}
{{- $defaults := include "reloader-match-labels.chart" $ctx | fromYaml -}}
{{- $_ := set $defaults "app.kubernetes.io/name" (include "reloader-name" $ctx) -}}
{{- $_ = set $defaults "app.kubernetes.io/instance" $ctx.Release.Name -}}
{{- $_ = set $defaults "helm.sh/chart" $chart -}}
{{- $_ = set $defaults "chart" $chart -}}
{{- $_ = set $defaults "heritage" $ctx.Release.Service -}}
{{- $_ = set $defaults "app.kubernetes.io/managed-by" $ctx.Release.Service -}}
{{- $_ = set $defaults "app.kubernetes.io/version" $ctx.Chart.AppVersion -}}
{{- $labels := include "reloader-merge-labels" (dict "context" $ctx "base" $defaults "labels" (get . "labels")) | fromYaml -}}
{{- if get . "selector" -}}
{{- $selectorLabels := include "reloader-pod-selector-labels.chart" $ctx | fromYaml -}}
{{- range $key, $value := $selectorLabels -}}
{{- if and (hasKey $labels $key) (ne (get $labels $key) $value) -}}
{{- fail (printf "reloader: the pod template label %q is set to %q, but it is a pod selector label with value %q. Selector labels (app, release and reloader.matchLabels) cannot be overridden on the pod template; remove %q from reloader.deployment.labels." $key (get $labels $key) $value $key) -}}
{{- end -}}
{{- end -}}
{{- $labels = mergeOverwrite $labels $selectorLabels -}}
{{- end -}}
{{- include "reloader-merge-labels" (dict "context" $ctx "base" $labels) -}}
{{- end -}}

{{/*
Create pod anti affinity labels
*/}}
{{- define "reloader-podAntiAffinity" -}}
podAntiAffinity:
  preferredDuringSchedulingIgnoredDuringExecution:
  - weight: 100
    podAffinityTerm:
      labelSelector:
        matchExpressions:
        - key: app.kubernetes.io/instance
          operator: In
          values:
          - {{ .Release.Name | quote }}
      topologyKey: "kubernetes.io/hostname"
{{- end -}}

{{/*
Create the name of the service account to use
*/}}
{{- define "reloader-serviceAccountName" -}}
{{- if .Values.reloader.serviceAccount.create -}}
    {{ default (include "reloader-fullname" .) .Values.reloader.serviceAccount.name }}
{{- else -}}
    {{ default "default" .Values.reloader.serviceAccount.name }}
{{- end -}}
{{- end -}}

{{/*
Create the annotations to support helm3
*/}}
{{- define "reloader-helm3.annotations" -}}
meta.helm.sh/release-namespace: {{ .Release.Namespace | quote }}
meta.helm.sh/release-name: {{ .Release.Name | quote }}
{{- end -}}

{{/*
Create the namespace selector if it does not watch globally
*/}}
{{- define "reloader-namespaceSelector" -}}
{{- if and .Values.reloader.watchGlobally .Values.reloader.namespaceSelector -}}
    {{ .Values.reloader.namespaceSelector }}
{{- end -}}
{{- end -}}

{{/*
Namespaces to watch in scoped mode: exactly the user-supplied reloader.namespaces,
trimmed, de-duped and sorted. The release namespace is intentionally NOT added here
— Reloader watches only what the user asked for. An empty result is not necessarily
global mode: with watchGlobally=false it becomes single-namespace mode (the release
namespace, injected via --namespaces by reloader-effectiveNamespaces-csv); only with
watchGlobally=true does empty mean watch-all.
Returns a JSON-encoded list; consumers use mustFromJson to iterate.
*/}}
{{- define "reloader-watchNamespaces" -}}
{{- $ns := .Values.reloader.namespaces | default list -}}
{{- if kindIs "string" $ns -}}
{{- $ns = splitList "," $ns -}}
{{- end -}}
{{- $clean := list -}}
{{- range $ns -}}
{{- $t := . | toString | trim -}}
{{- if $t -}}
{{- $clean = append $clean $t -}}
{{- end -}}
{{- end -}}
{{- $clean | uniq | sortAlpha | toJson -}}
{{- end -}}

{{/*
Comma-joined form of reloader-watchNamespaces, for the --namespaces CLI flag.
*/}}
{{- define "reloader-watchNamespaces-csv" -}}
{{- include "reloader-watchNamespaces" . | mustFromJson | join "," -}}
{{- end -}}

{{/*
The effective watched namespaces for the --namespaces CLI flag — the single
chart-side source of truth for watch scope, so the binary never has to fall back
to the KUBERNETES_NAMESPACE env:
  - scoped mode           -> the cleaned reloader.namespaces list
  - single-namespace mode -> the release namespace (watchGlobally=false, no list)
  - global mode           -> empty (no --namespaces flag; watch all)
Returns a comma-joined string ("" in global mode).
*/}}
{{- define "reloader-effectiveNamespaces-csv" -}}
{{- $watch := include "reloader-watchNamespaces" . | mustFromJson -}}
{{- if $watch -}}
{{- $watch | join "," -}}
{{- else if not .Values.reloader.watchGlobally -}}
{{- .Values.namespace | default .Release.Namespace -}}
{{- end -}}
{{- end -}}

{{/*
Whether Reloader runs in scoped mode. This is the single source of truth for the
scoped-vs-global decision: it is true only when the cleaned watch list
(reloader-watchNamespaces) is non-empty. Gate on this rather than the raw
.Values.reloader.namespaces, which is truthy even for values like " , " that trim
to an empty list (those must fall through to global/single-namespace mode).
Returns "true" (truthy) or "" (falsy).
*/}}
{{- define "reloader-isScoped" -}}
{{- if include "reloader-watchNamespaces" . | mustFromJson -}}
true
{{- end -}}
{{- end -}}

{{/*
Fails the render on an inconsistent namespace configuration: reloader.namespaces
(scoped mode) requires reloader.watchGlobally=false. Included from deployment.yaml
so it is validated once regardless of which templates render.
*/}}
{{- define "reloader-validate-namespaces" -}}
{{- if and .Values.reloader.watchGlobally (include "reloader-isScoped" .) -}}
{{- fail "reloader.namespaces is set but reloader.watchGlobally is true; set reloader.watchGlobally=false to use scoped namespace mode." -}}
{{- end -}}
{{- end -}}

{{/*
Name of the leader-election Lease. Must match the --leader-election-id flag
passed to the container, since the RBAC rules pin get/update to this name.
Defaults to the binary's own default when the value is unset.
*/}}
{{- define "reloader-leaderElectionId" -}}
{{- (.Values.reloader.leaderElection).id | default "reloader-leader-election" -}}
{{- end -}}

{{/*
RBAC rules Reloader needs in its own (release) namespace, independent of the
watched namespaces. Reloader publishes an internal meta-info ConfigMap there in
every mode, so configmap write access is always granted. The leader-election lease
lives in this namespace too, so under HA it is granted here in every mode and never
in the ClusterRole or the watched-namespace Roles; get/update are pinned to the one
lease Reloader actually locks on. In scoped mode the release namespace is not covered
by the watch RBAC, so the events Reloader emits there are granted here as well.
Expects the root context ($) as its argument.
*/}}
{{- define "reloader-release-rules" }}
  - apiGroups:
      - ""
    resources:
      - configmaps
    verbs:
      - get
      - create
      - update
      - patch
{{- if .Values.reloader.enableHA }}
  - apiGroups:
      - "coordination.k8s.io"
    resources:
      - leases
    verbs:
      - create
  - apiGroups:
      - "coordination.k8s.io"
    resourceNames:
      - {{ include "reloader-leaderElectionId" . | quote }}
    resources:
      - leases
    verbs:
      - get
      - update
{{- end }}
{{- if and (include "reloader-isScoped" .) .Values.reloader.enableHA }}
  - apiGroups:
      - ""
      - "events.k8s.io"
    resources:
      - events
    verbs:
      - create
      - patch
      - update
{{- end }}
{{- end -}}

{{/*
The namespaced RBAC rules granted to Reloader in every watched namespace.
Shared between the single-namespace Role and the per-namespace scoped Roles so
the rule set is defined once. Expects the root context ($) as its argument.
*/}}
{{- define "reloader-namespaced-rules" }}
  - apiGroups:
      - ""
    resources:
{{- if .Values.reloader.ignoreSecrets }}{{- else }}
      - secrets
{{- end }}
{{- if .Values.reloader.ignoreConfigMaps }}{{- else }}
      - configmaps
{{- end }}
    verbs:
      - list
      - get
      - watch
{{- if and (.Capabilities.APIVersions.Has "apps.openshift.io/v1") (.Values.reloader.isOpenshift) }}
  - apiGroups:
      - "apps.openshift.io"
      - ""
    resources:
      - deploymentconfigs
    verbs:
      - list
      - get
      - update
      - patch
{{- end }}
{{- if and (.Capabilities.APIVersions.Has "argoproj.io/v1alpha1") (.Values.reloader.isArgoRollouts) }}
  - apiGroups:
      - "argoproj.io"
    resources:
      - rollouts
    verbs:
      - list
      - get
      - watch
      - update
      - patch
{{- end }}
  - apiGroups:
      - "apps"
    resources:
      - deployments
      - daemonsets
      - statefulsets
    verbs:
      - list
      - get
      - watch
      - update
      - patch
{{- if .Values.reloader.ignoreCronJobs }}{{- else }}
  - apiGroups:
      - "batch"
    resources:
      - cronjobs
    verbs:
      - list
      - get
      - watch
      - update
      - patch
{{- end }}
{{- /* A Job recreated from a CronJob keeps its ownerReference (blockOwnerDeletion), so the Job
       path needs this too: it is left out only when both CronJobs and Jobs are ignored. */}}
{{- if not (and .Values.reloader.ignoreCronJobs .Values.reloader.ignoreJobs) }}
  - apiGroups:
      - "batch"
    resources:
      - cronjobs/finalizers
    verbs:
      - update
{{- end }}
{{- if .Values.reloader.ignoreJobs }}{{- else }}
  - apiGroups:
      - "batch"
    resources:
      - jobs
    verbs:
      - create
      - delete
      - list
      - get
      - watch
{{- end }}
{{- if .Values.reloader.enableCSIIntegration }}
  - apiGroups:
      - "secrets-store.csi.x-k8s.io"
    resources:
      - secretproviderclasspodstatuses
      - secretproviderclasses
    verbs:
      - list
      - get
      - watch
{{- end}}
  - apiGroups:
      - ""
      - "events.k8s.io"
    resources:
      - events
    verbs:
      - create
      - patch
      - update
{{- end -}}

{{/*
Normalizes global.imagePullSecrets to a list of objects with name fields.
Supports both of these in values.yaml:
  # - name: my-pull-secret
  # - my-pull-secret
*/}}
{{- define "reloader-imagePullSecrets" -}}
{{- range $s := .Values.global.imagePullSecrets }}
{{- if kindIs "map" $s }}
- {{ toYaml $s | nindent 2 | trim }}
{{- else }}
- name: {{ $s }}
{{- end }}
{{- end }}
{{- end -}}

{{/*
Common labels applied to every object this chart renders.
*/}}
{{- define "idp-app-operator.labels" -}}
app.kubernetes.io/name: idp-app-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: aep
{{- end -}}

{{/*
Selector labels — the stable subset used by the Deployment's pod selector.
*/}}
{{- define "idp-app-operator.selectorLabels" -}}
app.kubernetes.io/name: idp-app-operator
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

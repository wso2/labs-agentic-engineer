{{- /* The ClusterSecretStore the platform's secrets are pushed to and read
from: the one the OpenChoreo plane names (spec.secretStoreRef), which aectl
discovers and passes. */}}
{{- define "aep.platformSecretStore" -}}
{{- required "platformSecrets.secretStore is required: aectl passes the ClusterSecretStore its OpenChoreo plane names" .Values.platformSecrets.secretStore -}}
{{- end }}

{{- /* The one store entry that holds the platform's secrets
(platformSecrets.storeKey). aectl checks it by the same rule
(platformsecrets.ValidateStoreKey). */}}
{{- define "aep.storeKey" -}}
{{- $key := required "platformSecrets.storeKey is required" .Values.platformSecrets.storeKey -}}
{{- if not (regexMatch "^[a-z0-9-]+(/[a-z0-9-]+)*$" $key) -}}
{{- fail (printf "platformSecrets.storeKey %q: use lowercase letters, digits and -, with / between segments" $key) -}}
{{- end -}}
{{- $key -}}
{{- end }}

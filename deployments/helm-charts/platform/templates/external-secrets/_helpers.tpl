{{- /* The ClusterSecretStore the platform's secrets are pushed to and read
from: the one the OpenChoreo plane names (spec.secretStoreRef), which aectl
discovers and passes. */}}
{{- define "aep.platformSecretStore" -}}
{{- required "platformSecrets.secretStore is required: aectl passes the ClusterSecretStore its OpenChoreo plane names" .Values.platformSecrets.secretStore -}}
{{- end }}

{{- /* The store key of a platform secret path: platformSecrets.keyPrefix, then
the path without "aep/". aectl derives it by the same rule
(platformsecrets.StoreKey). Called with (dict "root" $ "path" "aep/..."). */}}
{{- define "aep.storeKey" -}}
{{- $prefix := trimSuffix "/" (required "platformSecrets.keyPrefix is required" .root.Values.platformSecrets.keyPrefix) -}}
{{- $key := printf "%s/%s" $prefix (trimPrefix "aep/" .path) -}}
{{- if not (regexMatch "^[a-z0-9-]+(/[a-z0-9-]+)*$" $key) -}}
{{- fail (printf "store key %q: use lowercase letters, digits and -, with / between segments" $key) -}}
{{- end -}}
{{- $key -}}
{{- end }}

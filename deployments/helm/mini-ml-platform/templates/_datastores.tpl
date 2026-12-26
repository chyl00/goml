{{- define "mini-ml-platform.postgresql.fullname" -}}
{{- printf "%s-postgresql" (include "mini-ml-platform.fullname" .) -}}
{{- end -}}

{{- define "mini-ml-platform.redis.fullname" -}}
{{- printf "%s-redis" (include "mini-ml-platform.fullname" .) -}}
{{- end -}}

{{- define "mini-ml-platform.mlflow.fullname" -}}
{{- printf "%s-mlflow" (include "mini-ml-platform.fullname" .) -}}
{{- end -}}

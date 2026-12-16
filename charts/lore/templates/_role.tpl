{{/*
The Deployment and Service of one of the service's roles:
(list <root> <role>), the role being api, ingest or worker. They are one
image run with a different argument, and they differ in what they
mount: see lore.role.secretVolumes.
*/}}
{{- define "lore.role.workload" -}}
{{- $ := index . 0 -}}
{{- $role := index . 1 -}}
{{- $r := index $.Values $role -}}
{{- include "lore.validateEnvCollisions" $ -}}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ include "lore.role.fullname" . }}
  namespace: {{ $.Release.Namespace }}
  labels:
    {{- include "lore.role.labels" . | nindent 4 }}
spec:
  replicas: {{ $r.replicaCount }}
  revisionHistoryLimit: {{ $.Values.revisionHistoryLimit }}
  selector:
    matchLabels:
      {{- include "lore.role.selectorLabels" . | nindent 6 }}
  template:
    metadata:
      annotations:
        checksum/config: {{ include "lore.configFile" $ | sha256sum }}
        {{- with $.Values.podAnnotations }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      labels:
        {{- include "lore.role.labels" . | nindent 8 }}
        {{- with $.Values.podLabels }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
    spec:
      {{- with $.Values.imagePullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      serviceAccountName: {{ ternary (include "lore.apiServiceAccountName" $) (include "lore.serviceAccountName" $) (eq $role "api") }}
      automountServiceAccountToken: {{ $.Values.serviceAccount.automount }}
      terminationGracePeriodSeconds: 60
      {{- with $.Values.podSecurityContext }}
      securityContext:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      containers:
        - name: {{ $role }}
          image: {{ include "lore.image" $ | quote }}
          imagePullPolicy: {{ $.Values.image.pullPolicy }}
          {{- if $.Values.command }}
          command:
            {{- toYaml $.Values.command | nindent 12 }}
          {{- else }}
          args:
            - {{ $role }}
          {{- end }}
          ports:
            - containerPort: {{ $.Values.config.port }}
              name: http
              protocol: TCP
            - containerPort: {{ $.Values.config.metricsPort }}
              name: metrics
              protocol: TCP
          {{- $hasConfigMap := or $.Values.configMap.data $.Values.configMap.existingConfigMap }}
          {{- $hasSecret := or (and $.Values.secrets.create $.Values.secrets.stringData) $.Values.secrets.existingSecret }}
          {{- if or $hasConfigMap $hasSecret }}
          envFrom:
            {{- if $hasConfigMap }}
            - configMapRef:
                name: {{ include "lore.configMapName" $ }}
            {{- end }}
            {{- if $hasSecret }}
            - secretRef:
                name: {{ include "lore.secretName" $ }}
            {{- end }}
          {{- end }}
          env:
            - name: LISTEN_ADDR
              value: ":{{ $.Values.config.port }}"
            - name: METRICS_ADDR
              value: ":{{ $.Values.config.metricsPort }}"
            - name: LOG_LEVEL
              value: {{ $.Values.config.logLevel | quote }}
            - name: POD_NAME
              valueFrom:
                fieldRef:
                  fieldPath: metadata.name
            - name: LORE_CONFIG
              value: /etc/lore/lore.hcl
            {{- include "lore.temporalEnv" $ | nindent 12 }}
            {{- with include "lore.tracingEnv" $ }}{{ . | nindent 12 }}{{ end }}
            {{- if eq $role "worker" }}
            {{- with $r.buildId }}
            - name: TEMPORAL_BUILD_ID
              value: {{ . | quote }}
            {{- end }}
            {{- if not (kindIs "invalid" $r.activityConcurrency) }}
            - name: WORKER_ACTIVITY_CONCURRENCY
              value: {{ $r.activityConcurrency | quote }}
            {{- end }}
            {{- end }}
            {{- with $.Values.extraEnv }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
            {{- with $r.extraEnv }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
          volumeMounts:
            - name: config
              mountPath: /etc/lore/lore.hcl
              subPath: lore.hcl
              readOnly: true
            {{- include "lore.role.secretMounts" . | nindent 12 }}
            {{- with $.Values.extraVolumeMounts }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
            {{- with $r.extraVolumeMounts }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
          {{- with $.Values.securityContext }}
          securityContext:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          {{- with $r.resources }}
          resources:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          {{- with $.Values.livenessProbe }}
          livenessProbe:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          {{- with $.Values.readinessProbe }}
          readinessProbe:
            {{- toYaml . | nindent 12 }}
          {{- end }}
      volumes:
        - name: config
          configMap:
            name: {{ include "lore.fullname" $ }}-config
        {{- include "lore.role.secretVolumes" . | nindent 8 }}
        {{- with $.Values.extraVolumes }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
        {{- with $r.extraVolumes }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      {{- with $.Values.nodeSelector }}
      nodeSelector:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with $.Values.affinity }}
      affinity:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with $.Values.tolerations }}
      tolerations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
---
apiVersion: v1
kind: Service
metadata:
  name: {{ include "lore.role.fullname" . }}
  namespace: {{ $.Release.Namespace }}
  labels:
    {{- include "lore.role.labels" . | nindent 4 }}
spec:
  type: {{ ($r.service | default dict).type | default "ClusterIP" }}
  ports:
    {{- with $r.service }}
    - port: {{ .port }}
      targetPort: http
      protocol: TCP
      name: http
    {{- end }}
    - port: {{ $.Values.config.metricsPort }}
      targetPort: metrics
      protocol: TCP
      name: metrics
  selector:
    {{- include "lore.role.selectorLabels" . | nindent 4 }}
{{- end }}

# Kubernetes manifests

Plain manifests composed with [Kustomize](https://kustomize.io/) (built into `kubectl`).

```
k8s/
├── base/                     # environment-agnostic
│   ├── kustomization.yaml
│   ├── network-policies.yaml # default-deny ingress, then web app and gateway <- world, services <- gateway, pgbouncer <- db services,
│   │                         # the db services' search feeds <- search-svc, otel-collector <- the Go services
│   ├── telemetry.env         # OpenTelemetry SDK settings of every Go service (OTLP endpoint, sampling)
│   ├── web-app/              # Deployment (nginx), Service, HTTPRoute (app host, /graphql -> api-gateway), HPA, PDB, ServiceAccount
│   ├── api-gateway/          # Deployment, Service, HTTPRoute, HPA, VPA, PDB, ServiceAccount, config.env
│   ├── users-svc/            # Deployment, Service, HPA, VPA, PDB, ServiceAccount, config.env
│   ├── posts-svc/
│   ├── comments-svc/
│   ├── mailer-svc/
│   ├── search-svc/           # Deployment, Service, HPA, VPA, PDB, ServiceAccount, config.env
│   ├── pgbouncer/            # Deployment, Service, PDB, ServiceAccount, config.env
│   └── otel-collector/       # OpenTelemetry Collector: Deployment, Service, PDB, ServiceAccount, config.yaml, config.env
├── addons/
│   └── jaeger/               # Jaeger in memory, a trace backend for dev (included by overlays/dev)
└── overlays/
    ├── dev/                  # namespace dev,  1-3 replicas per service
    ├── staging/              # namespace stg,  2-6 replicas
    └── prod/                 # namespace prod, 3-20 replicas
        ├── kustomization.yaml  # namespace, images, secrets, patches
        ├── namespace.yaml      # Pod Security "restricted" enforced
        ├── hpa-patch.yaml      # replica bounds
        ├── route-patch.yaml    # public hostnames (API and web app)
        └── secrets/*.env.example
```

## Cluster prerequisites

* Kubernetes 1.35 or later (in-place pod resize is GA there; 1.33/1.34 have it as beta).
* [metrics-server](https://github.com/kubernetes-sigs/metrics-server), for the HorizontalPodAutoscalers.
* [Vertical Pod Autoscaler](https://github.com/kubernetes/autoscaler/tree/master/vertical-pod-autoscaler) 1.6 or later, for `InPlaceOrRecreate`.
* A [Gateway API](https://gateway-api.sigs.k8s.io/) implementation with a Gateway named `public` in `gateway-system` that has an `https` listener. TLS is terminated there (for example with cert-manager's Gateway support). Change `parentRefs` in `base/api-gateway/httproute.yaml` and `base/web-app/httproute.yaml` if yours is named differently. The implementation must support `URLRewrite` and WebSocket upgrades (Envoy Gateway, Istio, Cilium, NGINX Gateway Fabric and most others do).
* A CNI that enforces NetworkPolicy (Calico, Cilium, ...).

## Deploy

The [Deploy workflow](../.github/workflows/deploy.yml) builds the images, pushes them to GitHub Container Registry and applies these overlays to dev, staging and prod after CI passes on `master`. The main [README](../README.md#continuous-delivery) lists the GitHub Environments and secrets it needs.

To apply an overlay by hand:

```bash
cd k8s/overlays/dev
for f in secrets/*.env.example; do cp "$f" "${f%.example}"; done   # then fill in the values
kustomize edit set image api-gateway=ghcr.io/benjsicam/react-golang-graphql-microservices/api-gateway:<commit sha>   # and the other images
kubectl apply -k .
```

`kubectl diff -k .` shows what would change first. The `.env` files are git-ignored. In production, an operator such as External Secrets or Sealed Secrets is a better source for the `database`, `cache`, `entity-cache`, `jwt`, `smtp` and `opensearch` Secrets than files on disk.

Postgres and Redis are not part of these manifests: use managed services or their own operators/charts, and point the `database`, `cache` and `entity-cache` secrets at them. The two Redis secrets name two different instances, because they need opposite eviction policies:

* `cache` (api-gateway): rate limits, refresh sessions, per-account token versions, password reset tokens and subscriptions. Set `maxmemory-policy noeviction`: an evicted token version would make revoked tokens valid again, and an evicted rate limit count would reset the limit.
* `entity-cache` (users-svc, posts-svc, comments-svc): the read cache of records by id. Set a `maxmemory` and `maxmemory-policy allkeys-lru`, and no persistence: everything in it can be read again from Postgres. `CACHE_TTL_SECONDS` in each service's `config.env` sets how long a record stays cached. In the `database` secret, `DB_HOST` stays `pgbouncer` and `DB_DIRECT_HOST`/`DB_DIRECT_PORT` name the Postgres server (see below).

OpenSearch is not part of these manifests either: use a managed service (Amazon OpenSearch Service, Aiven, ...) or the [OpenSearch Kubernetes operator](https://github.com/opensearch-project/opensearch-k8s-operator), version 3, and put its address and credentials in the `opensearch` secret (`OPENSEARCH_URL`, `OPENSEARCH_USERNAME`, `OPENSEARCH_PASSWORD`). Only search-svc uses it. Nothing in it needs a backup: search-svc creates the index when it is missing and fills it from the services' databases. Give search-svc's pods egress to it if your egress is restricted. While it is down, only searches fail: search-svc stops being ready, the gateway answers `search` with `SERVICE_UNAVAILABLE`, and the changes wait in the services' databases until it is back.

## Web app

The web app has a host of its own (`app.example.com`, `dev.app.example.com` and `stg.app.example.com` in the overlays' `route-patch.yaml`). Its HTTPRoute sends `/graphql` to api-gateway, rewritten to the gateway's `/` (subscriptions included), and every other path to the web-app pods, so the API is on the app's own origin: the `SameSite=Strict` cookies go with every request, and the gateway needs no `CORS_ORIGINS`. Each overlay sets the gateway's `PASSWORD_RESET_URL` to the reset page on its host; keep the two in step when you change the hostname. The gateway also stays reachable on its own host, for GraphiQL outside production and for other clients.

nginx runs as UID 101 with a read-only root filesystem (its pid and temporary files go to an `emptyDir` on `/tmp`), and needs about 64 MiB.

## Connection pooling

A `pgbouncer` Deployment ([PgBouncer](https://www.pgbouncer.org/) 1.26, `edoburu/pgbouncer` image) pools connections between the services and Postgres in transaction mode.

```
users-svc / posts-svc / comments-svc ──(queries)──> pgbouncer Service ──> Postgres (DB_DIRECT_HOST)
                     └───────────────(migrations, at startup)────────────────┘
```

* It reads the upstream address and credentials from the same `database` Secret (`DB_DIRECT_HOST`, `DB_DIRECT_PORT`, `DB_USERNAME`, `DB_PASSWORD`) and routes every database name to that server. Pool settings are in `base/pgbouncer/config.env`.
* **Sizing.** Each PgBouncer pod opens at most `MAX_DB_CONNECTIONS` (30) server connections, so Postgres sees at most replicas × 30. Replicas are fixed per overlay (dev 1, staging 2, prod 3) rather than autoscaled, because adding poolers adds server connections. Keep replicas × `MAX_DB_CONNECTIONS` below the database's `max_connections`, with headroom for migrations and admin sessions. One PgBouncer process handles thousands of queries per second on a single core.
* **Resiliency.** Service pods keep their connections to PgBouncer through a database restart or failover; queries queue for up to `QUERY_WAIT_TIMEOUT` (30 s) and server connections are recycled hourly (`SERVER_LIFETIME`) and re-resolve DNS every 30 s, so a moved endpoint is picked up. Readiness asks PgBouncer, not Postgres, so a database outage doesn't empty the Service.
* **Rolling restarts.** PgBouncer 1.23+ shuts down gracefully on SIGTERM, waiting for clients to leave; the services' `pg` pools close idle connections after 10 s, and `terminationGracePeriodSeconds` is 60.
* **Network policy.** `pgbouncer-ingress` admits only users-svc, posts-svc and comments-svc on port 5432. Egress stays open, as the services still reach Postgres directly for migrations.
* **TLS.** `SERVER_TLS_SSLMODE=prefer` encrypts the hop to Postgres when it offers TLS. Set `require` or `verify-full` (with a CA file mounted from a Secret) where your database enforces it.
* Hardened like the services: UID 70 (`postgres` in the image), read-only root filesystem, no capabilities. The entrypoint renders `pgbouncer.ini` and `userlist.txt` into a memory-backed `emptyDir` at `/etc/pgbouncer`.

## Tracing

Every Go service sends its spans over OTLP to the `otel-collector` Service in its namespace (`base/telemetry.env`), with its pod, node, deployment and namespace as resource attributes (the namespace is also `deployment.environment.name`). The collector, two stateless replicas, limits its memory, drops query strings from the spans, and exports to `OTLP_TRACES_ENDPOINT` over OTLP/gRPC with retries and a queue:

* **dev** exports to Jaeger in the namespace (`addons/jaeger`, in memory) and keeps every trace. See them with `kubectl -n dev port-forward svc/jaeger 16686`, then [http://localhost:16686](http://localhost:16686).
* **staging** (half the traces) and **prod** (one in ten) export to the placeholder endpoints in their `kustomization.yaml`: set them to your backend (Grafana Tempo, Jaeger with storage, or a vendor's OTLP endpoint). A backend that needs an API key takes a `headers` entry on the exporter in `base/otel-collector/config.yaml`, read from a Secret through an environment variable.

Sampling happens at the gateway (`OTEL_TRACES_SAMPLER_ARG`), and the microservices follow it. A backend that is down never fails a request: the collector retries, then drops.

## Resources and autoscaling

Starting requests, sized from what each service does (users-svc idles at about 55 MiB under a 256 MiB limit):

| Service      | CPU request | Memory (request = limit) | VPA memory range | Replicas dev / stg / prod |
|--------------|-------------|--------------------------|------------------|---------------------------|
| web-app      | 50m         | 64Mi                     | none             | 1-2 / 2-4 / 3-10          |
| api-gateway  | 250m        | 384Mi                    | 256Mi - 1Gi      | 1-3 / 2-6 / 3-20          |
| users-svc    | 150m        | 256Mi                    | 192Mi - 768Mi    | 1-3 / 2-4 / 3-12          |
| posts-svc    | 100m        | 256Mi                    | 192Mi - 768Mi    | 1-3 / 2-4 / 3-12          |
| comments-svc | 100m        | 256Mi                    | 192Mi - 768Mi    | 1-3 / 2-4 / 3-12          |
| mailer-svc   | 50m         | 160Mi                    | 128Mi - 512Mi    | 1-2 / 2-3 / 2-4           |
| search-svc   | 100m        | 192Mi                    | 128Mi - 512Mi    | 1-2 / 2-4 / 3-10          |
| pgbouncer    | 50m         | 64Mi (limit 128Mi)       | none             | 1 / 2 / 3 (fixed)         |

The gateway gets the most CPU because it parses and validates every GraphQL query, verifies JWTs, hashes passwords with bcrypt and fans out to every service.

**Horizontal and vertical scaling split by resource.** A VPA that changes CPU and memory requests fights an HPA that scales on CPU and memory utilization, because utilization is measured against those same requests: the VPA raises the request, utilization drops, the HPA removes pods, utilization climbs, and so on. So here:

* The **HPA scales on CPU only** (65-75% of the request). Request-serving Go work is CPU bound, and CPU tracks load closely.
* The **VPA controls memory only** (`controlledResources: [memory]`), in `InPlaceOrRecreate` mode. Memory is a poor HPA signal for Go services anyway: the runtime keeps freed heap around for reuse and returns it lazily, so memory-based scale-down rarely happens.
* CPU has a request and no limit, which avoids CFS throttling latency; memory has limit = request, and the VPA keeps that ratio.
* `GOMEMLIMIT` is set from the container's memory limit (`resourceFieldRef`), so the Go garbage collector works harder as the heap nears the limit instead of the container getting OOM-killed, and it follows the VPA. (`GOMAXPROCS` needs no setting: since Go 1.25 the runtime follows the container's CPU limit on its own.)
* `GOMEMLIMIT` is read at startup, so `resizePolicy` restarts the container (not the pod) on a memory resize; CPU resizes need no restart.
* HPA behavior scales up fast (double or +2 pods every 30 s) and down slowly (5-minute window, at most half the pods per minute).

To see what the VPA would do to CPU as well without letting it act, add a second VPA with `updateMode: "Off"` and `controlledResources: [cpu]` pointing at the same Deployment, and read its recommendation.

## Hardening

* The Go images are distroless (a static binary, no shell): pods run as UID 65532 (`nonroot`) with a read-only root filesystem, no capabilities, no privilege escalation and the RuntimeDefault seccomp profile; namespaces enforce the `restricted` Pod Security Standard. `/tmp` is an `emptyDir`. The migrations, applied by the binary at startup, work under these settings.
* Service account tokens are not mounted; no workload talks to the API server.
* Probes: a startup probe (up to 2 minutes, covering migrations), then liveness (`/healthz`, or gRPC health service `liveness`, which never touches the database) and readiness (`/readyz`, or the default gRPC health service, which checks the database).
* Rolling updates never drop below the current replica count (`maxUnavailable: 0`), a `preStop` sleep lets endpoints drain, and a PodDisruptionBudget allows one pod at a time to be evicted.
* Pods spread across zones and nodes (`topologySpreadConstraints`).
* Generated ConfigMaps and Secrets carry a content hash, so a config change rolls the pods that use it.

## Known limits

* **gRPC load balancing.** The gateway keeps one long-lived HTTP/2 connection to each service's ClusterIP, so pods the HPA adds to a backend get no traffic from gateway pods that were already connected. Either run a mesh that balances per request (Istio, Linkerd, Cilium) or set `grpc.max_connection_age_ms` on the services' gRPC servers so clients reconnect periodically.
* The gateway's `/readyz` fails when any backend but search-svc is down, which takes every gateway pod out of rotation at once. That keeps errors explicit, but you may prefer readiness on the gateway alone and per-field errors for the failing backend.

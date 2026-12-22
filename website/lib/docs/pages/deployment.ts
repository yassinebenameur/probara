import type { DocPage } from '../types';

export const DEPLOYMENT_PAGE: DocPage = {
  slug: 'deployment',
  group: 'Build & operate',
  title: 'Deployment',
  description:
    'Run Probara with local processes, Docker Compose, or Kubernetes and Helm, with explicit guidance for databases, NATS, ingress, private locations, migrations, scaling, and current packaging limitations.',
  eyebrow: 'Deployment guide',
  readingTime: '25 min read',
  keywords: [
    'deployment',
    'Docker Compose',
    'Kubernetes',
    'Helm',
    'PostgreSQL',
    'NATS',
    'ingress',
    'private locations',
  ],
  sections: [
    {
      id: 'choose-a-workflow',
      title: 'Choose a deployment workflow',
      blocks: [
        {
          type: 'table',
          columns: ['Workflow', 'Best for', 'What runs where'],
          rows: [
            [
              '`make start-all-local`',
              'Feature development and debugging',
              'PostgreSQL, NATS and the local AI container in Docker; locally built Go services and Next.js UI on the host.',
            ],
            [
              '`make start-all`',
              'Testing backend container images locally',
              'PostgreSQL, NATS, local AI, and Go services in Compose; Next.js UI still runs on the host.',
            ],
            [
              '`docker compose up -d` / `make up`',
              'Raw backend Compose lifecycle',
              'Compose services only. There is no frontend service in the current root Compose file.',
            ],
            [
              '`scripts/install.sh` ([release Compose](#release-compose))',
              'A single host from published images',
              'Every service, the operator UI and an `edge` proxy from the release images on GHCR, with generated secrets; nothing is built.',
            ],
            [
              'Helm chart',
              'Kubernetes staging and production',
              'Frontend, services, local AI inference, migration hook, and optionally embedded PostgreSQL/NATS in the cluster.',
            ],
          ],
        },
        {
          type: 'callout',
          tone: 'info',
          title: 'Use the matching stop command',
          text:
            'Stop local-process stacks with `make stop-all-local` and Docker-backed stacks with `make stop-all`. The restart targets call the matching stop/start pair.',
        },
      ],
    },
    {
      id: 'prerequisites',
      title: 'Prerequisites',
      blocks: [
        {
          type: 'list',
          items: [
            'Docker with Compose v2 for PostgreSQL, NATS, migrations, and container workflows.',
            'GNU Make and a Bash-compatible environment for repository scripts. On Windows, use WSL or another environment that can execute the Makefile’s Bash commands.',
            'Git LFS to build the local AI image from source: run `git lfs install` and `git lfs pull --include \'ai-service/artifacts/*/head.safetensors\'` once after cloning. Not needed when a release image is pulled or with `LOCAL_AI_DISABLED=true`.',
            'Go 1.26.12 for the main monorepo. The local launcher compares the installed major/minor version with the root `go.mod` directive.',
            'Node.js LTS and npm for the frontend. `scripts/start-ui.sh` can use nvm when it is available.',
            'Helm 3 and `kubectl` for Kubernetes deployment.',
            'A PostgreSQL 16-compatible database and NATS 2.10 or newer with JetStream for production when not using embedded chart dependencies.',
          ],
        },
        {
          type: 'paragraph',
          text:
            'The host agent (`probara-collector`) is not a separate Go module: `scripts/build-collector.sh` generates and cross-compiles a minimal OpenTelemetry Collector distribution from `collector/manifest.yaml` with a pinned builder version. Root `make test` covers the whole repository.',
        },
      ],
    },
    {
      id: 'prepare-secrets',
      title: 'Prepare required values',
      blocks: [
        {
          type: 'code',
          language: 'bash',
          title: 'Create local environment values',
          code: `cp .env.example .env

# Generate stable secrets; keep them across restarts and upgrades.
openssl rand -hex 32       # ADMIN_JWT_SECRET
openssl rand -base64 32    # PROBARA_SECRETS_KEY`,
        },
        {
          type: 'list',
          items: [
            'Set `ADMIN_JWT_SECRET` to a random value of at least 32 characters. Validation only rejects an empty value, so shipped placeholder defaults must be replaced deliberately.',
            'Set `PUBLIC_BASE_URL` to the [externally reachable API origin](/docs/configuration/#public-urls-and-private-location-auth). For local use, `http://localhost:8080` is appropriate.',
            'Set `PROBARA_SECRETS_KEY` before storing monitor credentials, notification secrets, location credentials, or tenant AI keys; see [encryption keys](/docs/configuration/#encryption-keys) for format and rotation.',
            'Do not set `PUBLIC_NATS_URL` until NATS authentication and an externally reachable TLS/WSS endpoint are ready.',
          ],
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Compose ships an insecure hardcoded secret',
          text:
            'The Compose model hardcodes an insecure `ADMIN_JWT_SECRET` default and never references `PUBLIC_BASE_URL`; the interpolated Compose variables (`STATUS_PAGE_PREVIEW_SECRET`, `STATUS_PAGE_SESSION_SECRET`, `STATUS_PAGE_INTERNAL_TOKEN`, `OIDC_*`, `AUDIT_RETENTION_DAYS`, `PROBARA_SECRETS_KEY`, `LOCAL_AI_*`) are optional, and `LOCAL_AI_TOKEN` falls back to a public development token. Populate `.env` anyway so the platform runs on real values instead of placeholders. The [release override](#release-compose) has none of these defaults: it requires every platform credential.',
        },
      ],
    },
    {
      id: 'local-process-stack',
      title: 'Local-process stack',
      blocks: [
        {
          type: 'code',
          language: 'bash',
          title: 'Start and stop',
          code: `make start-all-local

# Logs
tail -f /tmp/probara-*.log
tail -f /tmp/probara-ui.log

# Matching lifecycle
make restart-all-local
make stop-all-local`,
        },
        {
          type: 'paragraph',
          text:
            'The target starts PostgreSQL and NATS, bootstraps local database access, validates Go, runs migrations, builds downloadable collector binaries, builds and launches each Go service, starts the `local-ai` container in the background (the first image build takes several minutes; progress in `/tmp/probara-local-start.log`), and starts Next.js on `0.0.0.0:3000`. Until the container is up, or if it fails to start, API and worker report the model unavailable; the platform is never blocked. With no local image and the head weights still a Git LFS pointer, it only tries a pull. A local build is reused as is, so rebuild it with `docker compose build local-ai` after an `ai-service/` change. `LOCAL_AI_DISABLED=true` skips the container and turns the feature off.',
        },
        {
          type: 'definitions',
          items: [
            {
              term: '`.dev-secrets.key`',
              description:
                'Gitignored, persistent local encryption key created by the launcher.',
            },
            {
              term: '`.dev-local-ai-token`',
              description:
                'Gitignored per-checkout local AI bearer token, created on first start when `LOCAL_AI_TOKEN` is not exported, and passed to the container, API and worker.',
            },
            {
              term: '`/tmp/probara-*.pid` and `/tmp/probara-*.log`',
              description:
                'Local service process tracking and logs used by the start/stop scripts.',
            },
          ],
        },
      ],
    },
    {
      id: 'docker-compose',
      title: 'Docker Compose stack',
      blocks: [
        {
          type: 'code',
          language: 'bash',
          title: 'Docker-backed backend with local UI',
          code: `make start-all
make ps
make logs
make healthcheck
make stop-all`,
        },
        {
          type: 'code',
          language: 'bash',
          title: 'Raw Compose operations',
          code: `docker compose up -d
docker compose ps
docker compose logs -f
docker compose down`,
        },
        {
          type: 'table',
          columns: ['Component', 'Host port', 'Container behavior'],
          rows: [
            ['Frontend', '`3000`', 'Started on the host by Make; not a Compose service.'],
            ['API HTTP, health, readiness, metrics', '`8080`', 'All API routes, including `/metrics`, use the HTTP listener.'],
            [
              'API declared metrics port',
              '`9090`',
              'Mapped by Compose, but the API currently does not start a separate listener there.',
            ],
            ['Scheduler metrics/health', '`9091`', 'The scheduler’s real HTTP listener.'],
            [
              'Scheduler declared HTTP port',
              '`8081`',
              'Mapped by Compose, but scheduler has no listener on `HTTP_PORT`.',
            ],
            ['Worker metrics/health/mesh', '`9092`', 'Metrics listener and mesh echo.'],
            [
              'Worker dedicated mesh HTTP',
              'Not published (`8083` inside container)',
              'Starts because HTTP and metrics ports differ; Compose exposes only metrics port.',
            ],
            ['Status pages', '`8082`', 'Public rendered pages and status HTTP routes.'],
            ['Status metrics/health', '`9093`', 'Separate operational listener.'],
            ['Alerter metrics/health', '`9094`', 'Only published alerter listener.'],
            ['PostgreSQL', '`5432`', 'Development database, user/database/password `probara`.'],
            ['NATS', '`4222`', 'Client connection; no local authentication or TLS.'],
            ['NATS monitor', '`8222`', 'NATS HTTP monitoring endpoint.'],
            ['Local AI inference', '`8090` on `127.0.0.1` only', 'CPU inference for API and worker; `/healthz`, authenticated `/readyz`, `/metrics`.'],
          ],
        },
        {
          type: 'paragraph',
          text:
            'Local AI is on by default. Compose pulls `LOCAL_AI_IMAGE` and builds it from `ai-service/` only when the pull fails; that build fails on purpose unless the committed artifact is release-approved, and a failed build aborts a whole `docker compose up`. The Make targets (`up`, `build`, `rebuild`, `start-all`, `start-all-local`) therefore start the platform first and `local-ai` separately, tolerating its failure. With plain Compose and no pullable approved image, name the services you want (`docker compose up -d postgres nats migrations api scheduler worker status-page alerter`) or set `LOCAL_AI_IMAGE` to an image you already have. `LOCAL_AI_DISABLED=true` turns the feature off and makes the Make targets skip `local-ai`, but plain `docker compose up` still pulls or builds the service.',
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Compose is a development profile',
          text:
            'It exposes PostgreSQL and an unauthenticated plaintext NATS broker on host ports, uses development credentials, and omits most advanced environment variables. Do not publish this topology directly to the internet.',
        },
      ],
    },
    {
      id: 'compose-contract-gaps',
      title: 'Compose contract gaps',
      blocks: [
        {
          type: 'list',
          items: [
            'API, scheduler, and worker all use stream `check-jobs` and subject `check.job`, so scheduled and on-demand jobs share one subject contract. If you change these values, change them on all three services together.',
            'The root `.env` file is not passed as a service `env_file`; only variables explicitly declared in Compose reach containers. `PROBARA_SECRETS_KEY` is forwarded from the shell environment to the api, scheduler, worker, and alerter services.',
            'SMTP, asynchronous notifications, public NATS authorization, scheduler mesh/purge, and many result-ingest settings are not wired. The [release override](#release-compose) adds SMTP and NATS authorization.',
            'Without an exported `LOCAL_AI_TOKEN` (shell or `.env`), `local-ai`, API and worker share a fixed development token that is public in the repository. That is tolerable only because port 8090 is bound to loopback; set your own (`openssl rand -hex 32`) on any shared host. `make start-all-local` generates a per-checkout token instead.',
            'The commented private-location worker example omits required `LOCATION_CREDENTIAL` and should not be enabled as written.',
            'The API and worker correctly share the `synthetic_artifacts` volume used for failure screenshots. Trace and HAR capture are configured by the schema but are not implemented by the current worker.',
          ],
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Do not hide these gaps with documentation-only values',
          text:
            'Adding an entry to `.env` does not repair the Compose wiring for variables that are not forwarded. Customize the service environment explicitly for anything beyond the declared variables, and keep queue stream/subject values identical across the API, scheduler, and workers.',
        },
      ],
    },
    {
      id: 'release-compose',
      title: 'Release Compose install',
      intro:
        'For a single host without building anything: `docker-compose.release.yml` is an override of `docker-compose.yml` that swaps every build for the release image on GHCR (`ghcr.io/yassinebenameur/probara-<service>:${PROBARA_VERSION}`), adds the operator UI behind an `edge` reverse proxy, turns NATS authentication and the websocket listener on, and makes every platform credential a required variable. `scripts/install.sh` downloads both files at a release tag and writes `.env`.',
      blocks: [
        {
          type: 'code',
          language: 'bash',
          title: 'Install, upgrade, operate',
          code: `# Newest release (prereleases included) into ./probara, then start it
curl -fsSL https://raw.githubusercontent.com/yassinebenameur/probara/main/scripts/install.sh | bash

# A pinned release into another directory
bash install.sh --version 2.1.0 --dir /opt/probara

# Upgrade: rewrites PROBARA_VERSION in .env, keeps every secret
bash install.sh --version 2.2.0 --dir /opt/probara

cd /opt/probara && docker compose ps     # .env names both Compose files`,
        },
        {
          type: 'list',
          items: [
            'The script is idempotent and never overwrites a value already in `.env`; it generates only missing or empty secrets: `ADMIN_JWT_SECRET`, `PROBARA_SECRETS_KEY`, `POSTGRES_PASSWORD`, `NATS_PLATFORM_PASSWORD`, `LOCAL_AI_TOKEN`, `STATUS_PAGE_PREVIEW_SECRET`, `STATUS_PAGE_SESSION_SECRET`, `STATUS_PAGE_INTERNAL_TOKEN`, `BOOTSTRAP_SETUP_CODE`, and the auth-callout issuer pair `NATS_LOCATION_AUTH_ISSUER_SEED` / `_PUBLIC_KEY` (made with `nk` in the pinned `natsio/nats-box` image). Every form Compose accepts counts as set, including `export KEY=v`, `KEY = v`, `KEY: v`, quoted values and inline comments. `--version` is the one value it replaces. Options: `--dir`, `--version`, `--source <checkout>` (copy the Compose files instead of downloading), `--no-start`.',
            'Back up `.env`. `PROBARA_SECRETS_KEY` decrypts every stored credential, and `POSTGRES_PASSWORD` is fixed when the database volume is first created.',
            'First administrator: the UI is published, so the first-administrator form asks for a one-time setup code (`BOOTSTRAP_SETUP_CODE`, five groups of four characters). The script generates it once, prints it with the UI address when it finishes, and keeps it in `.env`; anyone who reaches the UI without it cannot claim the install. It has no effect once the first administrator exists.',
            'Generated values are hex or base64 because Compose embeds the database and NATS passwords in connection URLs; if you write your own, keep them URL-safe and free of `$`.',
            'Credentials of optional features stay optional and never fall back to a development value: `SMTP_PASSWORD`, `OIDC_CLIENT_SECRET` (empty instead of the Dex development secret) and `STATUS_PAGE_VAPID_PRIVATE_KEY`.',
            'Published ports: the UI on `3000` (`PROBARA_UI_PORT`), served by the `edge` proxy (Caddy), and status pages on `8082` (`PROBARA_STATUS_PAGE_PORT`). The API is reached through the UI\'s `/api` proxy; the frontend itself, PostgreSQL, NATS client and monitoring ports, and every metrics port stay on the Compose networks. Put HTTPS in front, then set `PUBLIC_BASE_URL` (the UI origin) and `ADMIN_COOKIE_SECURE=true` in `.env` and run `docker compose up -d`.',
            'Client IPs: every browser request reaches the API through the frontend, so without help the API would see one client for everyone. `edge` replaces any `X-Forwarded-For` with the client it resolves and drops every other client-address header (`X-Real-IP`, `True-Client-IP`, `Forwarded`, `X-Client-IP`, `CF-Connecting-IP`, `X-Cluster-Client-IP` and similar); the frontend, reachable only through `edge`, forwards that value, and the API trusts exactly the frontend\'s address (`TRUSTED_PROXY_CIDRS` = `PROBARA_FRONTEND_IP/32`, default `172.31.213.10`). `edge`, the frontend and the API share a separate `probara-front` network that the worker is not on, because the worker sends tenant-defined HTTP requests with arbitrary headers and must not be able to speak to a trusted proxy. If `probara-front`\'s subnet (`PROBARA_FRONT_SUBNET`, default `172.31.213.0/24`) collides with a host network, change it together with `PROBARA_FRONTEND_IP` (inside the subnet) and `PROBARA_FRONT_IP_RANGE` (default `172.31.213.128/25`, the range dynamic addresses come from, which must exclude the frontend\'s). A client cannot choose its address by sending its own header.',
            'Behind your own TLS proxy or load balancer, set `PROBARA_TRUSTED_PROXIES` (space-separated CIDRs) to its address as the `edge` container sees it, or every client looks like that proxy; `edge` then takes the rightmost untrusted address of the incoming chain, so that proxy must append to `X-Forwarded-For`. Where Docker\'s userland proxy handles published ports (Docker Desktop, rootless), every connection arrives from the network gateway and real client addresses are lost before `edge`; on Linux with the default iptables publishing they are preserved.',
            'Private locations: the broker\'s [websocket listener](#nats-websocket) is published on `127.0.0.1:8443` (`NATS_WEBSOCKET_PUBLISH`) for a TLS reverse proxy on the host to front on 443. Set `PUBLIC_NATS_URL=wss://<that host>` in `.env` to enable the deploy snippets.',
            'Status page [custom domains](/docs/status-pages/#custom-domains): set `STATUS_PAGE_BASE_URL` (the installer writes it empty) to your public status URL and `STATUS_PAGE_CNAME_TARGET` in `.env` to the host your status pages are published on — the API keeps custom domains off until the base URL (or `STATUS_PAGE_PLATFORM_HOSTS`) is a public name — and terminate TLS for each custom domain in your own reverse proxy in front of the status-page port, passing the original `Host` header (see the example below). The bundled `edge` proxy serves only the UI.',
            'Local AI runs through the `local-ai` Compose profile, which the script puts in `COMPOSE_PROFILES`. To run without it, set `COMPOSE_PROFILES=` and `LOCAL_AI_DISABLED=true` in `.env`.',
            'SMTP: fill `SMTP_HOST`, `SMTP_PORT`, `SMTP_USE_TLS`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` and `APP_BASE_URL` in `.env`; the release override passes them to the API, worker and alerter.',
            'Public origins: the script leaves `APP_BASE_URL` (the UI) and `STATUS_PAGE_BASE_URL` (the status pages, e.g. `https://status.example.com`) empty in `.env` and says so when it finishes; nothing defaults to `localhost`. `STATUS_PAGE_BASE_URL` reaches the status service (canonical links, `og:url`, feed links, push deep links), the API (which hands it to the operator UI for its status-page links and template preview) and the frontend (that preview\'s CSP). Empty, the status service leaves those links out or root-relative, and the UI links to status pages on its own origin, which on this stack is not where they are served: set it once the host is reachable.',
            'Migrations: the `migrations` service runs to completion before the API, scheduler, worker, status service and alerter start (`depends_on` with `service_completed_successfully`), on the first start and after every upgrade.',
            'Container names are fixed (`probara-*`), so one host runs either this stack or the development stack, not both. Needs Docker Compose 2.24.4 or newer.',
          ],
        },
        {
          type: 'code',
          language: 'text',
          title: 'Caddyfile on the host: status pages and their custom domains over HTTPS',
          code: `# The platform's status host; also the CNAME target
# (STATUS_PAGE_BASE_URL=https://status.example.com and
# STATUS_PAGE_CNAME_TARGET=status.example.com in .env).
status.example.com, status.customer.example {
	# Caddy obtains a certificate per name and forwards the original Host,
	# which is what selects a page on its custom domain.
	reverse_proxy 127.0.0.1:8082
}`,
        },
        {
          type: 'paragraph',
          text:
            'Set `STATUS_PAGE_BASE_URL` to the platform\'s public status URL: with it, the status service serves its pages only on that host (and `STATUS_PAGE_PLATFORM_HOSTS`), so adding a custom domain to the site list before it is verified is harmless — it answers not found until then, and again if the domain fails or is removed in the UI. Left empty (the installer\'s default), the service cannot tell its own hosts from others and serves every page on any host but a verified domain: never route a custom domain to it like that. Caddy\'s certificate request for a domain succeeds only once its CNAME resolves to this host. Session cookies on custom domains are always `Secure`.',
        },
      ],
    },
    {
      id: 'helm-install',
      title: 'Install with Helm',
      blocks: [
        {
          type: 'code',
          language: 'yaml',
          title: 'Minimal values.prod.yaml',
          code: `image:
  tag: "pin-an-immutable-release"

secrets:
  adminJwtSecret: "replace-with-at-least-32-random-characters"
  probaraSecretsKey: "base64-encoded-32-byte-key"

api:
  publicBaseURL: "https://probara.example.com"

ingress:
  enabled: true
  className: nginx
  hosts:
    - host: probara.example.com
      paths:
        - path: /
          pathType: Prefix
  tls:
    - secretName: probara-tls
      hosts:
        - probara.example.com`,
        },
        {
          type: 'code',
          language: 'bash',
          title: 'Install or upgrade',
          code: `helm lint ./helm/monitoring-platform \\
  --set secrets.adminJwtSecret="$(openssl rand -hex 32)" \\
  --set api.publicBaseURL="https://probara.example.com"

helm upgrade --install probara ./helm/monitoring-platform \\
  --namespace probara \\
  --create-namespace \\
  --values values.prod.yaml

kubectl -n probara get pods,svc,ingress
kubectl -n probara get jobs`,
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Pin image tags in production',
          text:
            'The default image tag follows the chart’s `appVersion`, so a chart upgrade also moves every image. Pin immutable backend, frontend, migration and local AI image tags so images change only when you decide. Retain JWT and encryption keys across every upgrade; changing them invalidates sessions or makes stored ciphertext unreadable.',
        },
      ],
    },
    {
      id: 'helm-values-global-infrastructure',
      title: 'Helm values: images and infrastructure',
      blocks: [
        {
          type: 'table',
          columns: ['Value', 'Default', 'Meaning'],
          rows: [
            [
              '`global.imageRegistry`',
              'Empty',
              'Declared but currently not used when rendering image names.',
            ],
            [
              '`global.imagePullPolicy`',
              '`IfNotPresent`',
              'Global backend pull policy; also wins over the frontend-specific pull policy in current templates.',
            ],
            ['`image.repository`', '`ghcr.io/yassinebenameur/probara`', 'Backend image base repository.'],
            ['`image.tag`', 'Empty: the chart’s `appVersion`', 'Tag for every Probara image (backend services, migrations, frontend and local AI, unless their own `tag` is set). Each release pushes all images under its version, so the chart’s own version always resolves; `latest` exists only for stable releases, never on the prerelease line. Pin for production.'],
            ['`image.pullSecrets`', '`[]`', 'Backend registry pull secrets.'],
            ['`postgresql.enabled`', '`true`', 'Deploy embedded PostgreSQL StatefulSet.'],
            ['`postgresql.externalUrl`', 'Empty', 'Used when embedded PostgreSQL is disabled. Required in that mode unless an existing Secret supplies the DSN — an empty external URL now fails the render instead of starting pods with a blank DSN.'],
            [
              '`postgresql.existingSecret`, `.existingSecretKey`',
              'Empty, `postgres_url`',
              'Read the full DSN from a Secret you supply instead of `externalUrl` or the embedded credentials. Works in either mode and takes precedence over both.',
            ],
            ['`postgresql.image`', '`postgres:16-alpine`', 'Embedded database image.'],
            ['`postgresql.auth.username`', '`probara`', 'Embedded database user.'],
            ['`postgresql.auth.password`', '`probara-secret`', 'Embedded password; replace it.'],
            ['`postgresql.auth.database`', '`probara`', 'Embedded database name.'],
            [
              '`postgresql.auth.existingSecret`, `.existingSecretUserKey`, `.existingSecretPasswordKey`',
              'Empty, `postgresql_username`, `postgresql_password`',
              'Embedded-server credentials from a Secret you supply. Requires the DSN to be externalized too — via `postgresql.existingSecret` or the chart-wide `secrets.existingSecret` — because Helm cannot compose a DSN out of values it is not allowed to read. The render fails if neither is set.',
            ],
            ['`postgresql.persistence.enabled`', '`true`', 'Use a PVC for database data.'],
            ['`postgresql.persistence.size`', '`10Gi`', 'Database PVC request.'],
            ['`postgresql.persistence.storageClass`', 'Empty', 'Cluster default storage class.'],
            ['`postgresql.resources`', '100m/256Mi request; 500m/512Mi limit', 'Embedded database resources.'],
            ['`nats.enabled`', '`true`', 'Deploy embedded NATS StatefulSet.'],
            ['`nats.externalUrl`', 'Empty', 'Used when embedded NATS is disabled.'],
            [
              '`nats.existingSecret`, `.existingSecretKey`',
              'Empty, `nats_url`',
              'Read the full broker URL — credentials included — from a Secret you supply. Required alongside `nats.auth.platformPasswordExistingSecret` on the embedded broker (or covered by the chart-wide `secrets.existingSecret`), since the chart otherwise has to compose the URL around a password it cannot read.',
            ],
            [
              '`nats.auth.platformPasswordExistingSecret`, `.platformPasswordExistingSecretKey`',
              'Empty, `nats_platform_password`',
              'Platform-user password for the embedded broker. It reaches nats-server as a `--pass` argument, substituted by Kubernetes from a Secret-backed environment variable, so no password is written into the ConfigMap in either mode. It deliberately does not travel through `nats.conf` — nats-server re-parses an expanded `$VAR` as configuration, which breaks purely numeric or space-bearing passwords.',
            ],
            [
              '`nats.auth.locationIssuerSeedExistingSecret`, `.locationIssuerSeedExistingSecretKey`',
              'Empty, `nats_location_auth_issuer_seed`',
              'Auth-callout account seed for the API. The matching public key stays a plain ConfigMap value.',
            ],
            [
              '`nats.image`',
              '`nats:2.14-alpine`',
              'Embedded broker image. A broker that ran 2.10 upgrades its stored streams in place; afterwards, do not go back below 2.11.9, because the stream state files change format.',
            ],
            [
              '`nats.websocket.enabled`, `.port`',
              '`false`, `8443`',
              'Serves the embedded broker\'s [websocket listener](#nats-websocket) (plaintext inside the cluster) and adds a `websocket` port to the NATS Service. The broker then reads a `nats.conf` even without auth, and a config change rolls the NATS pod.',
            ],
            [
              '`nats.websocket.ingress.enabled`, `.host`, `.path`, `.className`, `.annotations`, `.tls`',
              '`false`, empty, `/`, `ingress.className`, nginx proxy timeouts of 3600 s, `[]`',
              'A separate Ingress for the listener, where TLS terminates. Requires `nats.websocket.enabled`, `nats.auth.enabled` and a `tls` entry (the render fails otherwise: location credentials would cross the network in clear while the API advertises `wss://`). On a host that is also in `ingress.hosts`, give it its own path such as `/nats`: the render refuses `/` there.',
            ],
            [
              '`nats.websocket.ingress.tlsTerminatedUpstream`',
              '`false`',
              'Set `true` only when a load balancer in front of the ingress (for example an AWS ALB holding the certificate) terminates TLS, so `tls` may stay empty.',
            ],
            ['`nats.persistence.enabled`', '`true`', 'Persist JetStream state.'],
            ['`nats.persistence.size`', '`1Gi`', 'NATS PVC request.'],
            ['`nats.persistence.storageClass`', 'Empty', 'Cluster default storage class.'],
            ['`nats.resources`', '50m/64Mi request; 200m/256Mi limit', 'Embedded NATS resources.'],
          ],
        },
      ],
    },
    {
      id: 'helm-values-auth-services',
      title: 'Helm values: auth and service workloads',
      blocks: [
        {
          type: 'table',
          columns: ['Value family', 'Defaults', 'Meaning / caveat'],
          rows: [
            [
              '`extraEnv`, `<service>.extraEnv`',
              '`[]`',
              'Standard EnvVar entries appended to workloads: top-level `extraEnv` reaches every workload (including the migrations job); per-service lists (`api`, `scheduler`, `worker`, `alerter`, `statusPage`, `frontend`, `migrations`) reach one. `worker.extraEnv` also applies to location workers, and each `worker.locations` entry may carry its own `extraEnv`. Use this for any supported runtime variable without a dedicated chart value (rotation keys, SSRF policy). Top-level `extraEnv` never reaches the local AI pod, which holds no platform credentials; it has its own `localAI.extraEnv`. Notification egress (`NOTIFICATION_BLOCK_PRIVATE_IPS`, `NOTIFICATION_ALLOWED_CIDRS`) blocks private destinations by default; to let channels reach an internal receiver, set the allow-list through top-level `extraEnv` so the API, worker and alerter all get it.',
            ],
            [
              '`smtp.host`, `.port`, `.useTLS`, `.from`, `.username`, `.password`, `.existingSecret`, `.existingSecretKey`',
              '`""`, `465`, `true`, `""`, `""`, `""`, `""`, `password`',
              'Mail transport for email alert channels, rendered into the API, worker, and alerter together — the API needs it for the channel test endpoint, not only the alerter. Empty `host` disables email delivery. `useTLS` selects implicit TLS (pair with port 465), not STARTTLS. Prefer `existingSecret` over an inline `password`.',
            ],
            [
              '`auth.auditRetentionDays`',
              '`365`',
              'Audit retention days; `0` preserves records indefinitely.',
            ],
            [
              '`auth.oidc.*`',
              'Disabled; blank issuer/client; scopes `openid profile email`; groups claim `groups`; label `SSO`; JIT viewer/default tenant',
              'Platform OIDC settings. Secret is `secrets.oidcClientSecret`. Add `groups` to `auth.oidc.scopes` when using OIDC group mappings.',
            ],
            [
              '`secrets.existingSecret`',
              'Empty',
              'Chart-wide fallback Secret backing every credential without a per-field reference. When set the chart renders no Secret of its own. See “Secrets from an external secret manager” below for the key names.',
            ],
            [
              '`secrets.adminJwtSecret`',
              'Insecure placeholder default',
              'Ships as `change-me-in-production-jwt-secret-minimum-32-chars`; no template validation rejects it, so replace it with at least 32 random characters, or point `secrets.adminJwtSecretExistingSecret` at a Secret.',
            ],
            [
              '`secrets.initialApiKey`',
              'Insecure placeholder',
              'Stored in the chart Secret but not consumed by any bootstrap path. It does not create an API key.',
            ],
            [
              '`secrets.probaraSecretsKey`',
              'Empty',
              'Base64 32-byte encryption key, provided to the API, scheduler, worker, and alerter. Supplied by either the literal or an existing Secret; with neither, the key is absent and at-rest encryption stays off.',
            ],
            [
              '`secrets.oidcClientSecret`',
              'Empty',
              'Required when OIDC is enabled — the render now fails if neither it nor `secrets.oidcClientSecretExistingSecret` is set, instead of leaving the API pod unable to start on a missing Secret key.',
            ],
            [
              '`secrets.statusPagePreviewSecret`',
              'Empty',
              'Shared key for status page draft-preview tokens (`STATUS_PAGE_PREVIEW_SECRET`), rendered into both the API and the status service. Empty leaves preview-token enforcement off. From `secrets.statusPagePreviewSecretExistingSecret` (key `status_page_preview_secret`) the key must exist, so a misspelt Secret or key stops the pods instead of quietly turning enforcement off; in the chart-wide `secrets.existingSecret` it stays optional.',
            ],
            [
              '`secrets.statusPageSessionSecret`',
              'Empty',
              'Signs visitor sessions on [password and private status pages](/docs/status-pages/#visibility) (`STATUS_PAGE_SESSION_SECRET`, status service only, at least 32 characters). Empty with a chart-managed `adminJwtSecret`: derived from it (a domain-separated SHA-256), stable across upgrades and GitOps renders; rotating the JWT secret rotates it and signs visitors out, and with the shipped placeholder JWT secret it is a well-known value like that secret. When `adminJwtSecret` comes from an existing Secret the chart cannot derive it: set this value or `secrets.statusPageSessionSecretExistingSecret` (key `status_page_session_secret`, which must exist), or those pages stay closed and the install notes say so. With the chart-wide `secrets.existingSecret`, add `status_page_session_secret` to that Secret (optional there).',
            ],
            [
              '`secrets.statusPageInternalToken`',
              'Empty',
              'Presented by the status service when it forwards a visitor\'s [email subscription](/docs/status-pages/#email-subscribers) to the API (`STATUS_PAGE_INTERNAL_TOKEN`, rendered into both, at least 32 characters); the API answers those routes for nothing else. Empty with a chart-managed `adminJwtSecret`: derived from it like the session secret. With an external JWT secret set it or `secrets.statusPageInternalTokenExistingSecret` (key `status_page_internal_token`), or no page can take email subscribers. With the chart-wide `secrets.existingSecret`, add `status_page_internal_token` to that Secret (optional there).',
            ],
            [
              '`statusPage.cookieSecure`',
              'Empty (derived)',
              'Secure attribute of the visitor session cookie (`STATUS_PAGE_COOKIE_SECURE`). Empty: on when `statusPage.baseUrl` is `https://`, else per request over HTTPS, which behind the ingress needs `trustedProxyCIDRs`. Set `"true"` behind TLS without a base URL.',
            ],
            [
              '`api.cookieSecure`',
              'Empty (derived)',
              'Secure attribute of the session cookies. Empty derives it: on when `api.publicBaseURL` is an `https://` origin. Set `"true"` behind TLS termination without a public base URL, or `"false"` to force it off.',
            ],
            [
              '`secrets.<field>ExistingSecret`, `.<field>ExistingSecretKey`',
              'Empty; canonical key name',
              'Per-field overrides for `adminJwtSecret`, `probaraSecretsKey`, and `oidcClientSecret`. They win over `secrets.existingSecret` and may point at different Secrets, so chart-managed, chart-wide, and per-field sources mix field by field.',
            ],
            [
              '`migrations.enabled`',
              '`true`',
              'Creates the migration hook Job: `post-install` on a first install (after the embedded PostgreSQL exists), `pre-upgrade` on every upgrade, so new pods never start against an old schema. See [Migrations, upgrades, and rollback](#migrations-upgrades).',
            ],
            [
              '`migrations.image.repository`, `.tag`, `.resources`',
              'Derived image; 50m/64Mi request, 200m/256Mi limit',
              'Override migration image independently when needed.',
            ],
            [
              '`api.enabled`, `.replicas`, `.httpPort`, `.metricsPort`, `.logLevel`',
              '`true`, `2`, `8080`, `9090`, `info`',
              'API workload. `publicBaseURL` is optional: set it to the external origin (agent installers, push webhook URLs, the default OIDC callback, and a Secure session cookie when it is `https://`).',
            ],
            [
              '`api.publicBaseURL`, `.publicNatsURL`',
              'Empty',
              'External API origin and optional external TLS/WSS NATS endpoint. With `.publicNatsURL` empty and the NATS websocket ingress on, the API advertises `wss://<nats.websocket.ingress.host><path>`.',
            ],
            [
              '`api.locationWorkerImage`',
              'Empty: `{image.repository}-worker:{image tag}`',
              'Image the generated [location-worker snippets](/docs/locations/#create-and-deploy) reference (`LOCATION_WORKER_IMAGE`). The default is the worker this release deploys; override it when remote sites pull from a mirror.',
            ],
            [
              '`scheduler.enabled`, `.replicas`, `.metricsPort`, `.logLevel`',
              '`true`, `1`, `9090`, `info`',
              'Scheduling and retention workload.',
            ],
            [
              '`scheduler.checkJobStream`, `.checkJobSubject`, `.intervalSeconds`',
              '`check-jobs`, `check.job`, `5`',
              'The check-job queue for the whole release: the API, scheduler, default workers and every `worker.locations` entry all take these two values.',
            ],
            [
              '`scheduler.retentionCleanup*`',
              '`true`, hour `2`, batch `5000`, max `200000`',
              'Scheduled telemetry retention limits.',
            ],
            [
              '`worker.enabled`, `.replicas`, `.metricsPort`, `.httpPort`, `.logLevel`',
              '`true`, `2`, `9090`, `8080`, `info`',
              'Default check-execution fleet and mesh echo port.',
            ],
            [
              '`worker.consumerName`, `.concurrency`',
              '`worker`, `10`',
              'Durable consumer name and worker parallelism. The legacy `worker.checkJobStream` / `.checkJobSubject` keys are unset by default; when set they must equal the scheduler values or the render fails.',
            ],
            [
              '`worker.autoscaling.*`',
              'Disabled; 2–10 replicas; 80% CPU',
              'Creates an HPA for the default worker deployment.',
            ],
            [
              '`worker.pingGroupRange`',
              '`"0 2147483647"`',
              'The `net.ipv4.ping_group_range` pod sysctl on the default workers and every `worker.locations` entry (an entry may set its own), which [ping monitors](#ping-sockets) need. `""` leaves the node runtime\'s value, for clusters whose policy forbids pod sysctls.',
            ],
            [
              '`alerter.enabled`, `.replicas`, `.metricsPort`, `.logLevel`',
              '`true`, `2`, `9090`, `info`',
              'Alert evaluation workload. SMTP comes from the top-level `smtp` block; other advanced alert settings are not chart values.',
            ],
          ],
        },
        {
          type: 'paragraph',
          text:
            'Each service group also accepts a standard `resources.requests` and `resources.limits` object. Defaults are intentionally small and should be sized from observed check volume, job latency, database load, and notification throughput.',
        },
      ],
    },
    {
      id: 'helm-values-edge',
      title: 'Helm values: status, frontend, ingress, and pod policy',
      blocks: [
        {
          type: 'table',
          columns: ['Value family', 'Defaults', 'Meaning / caveat'],
          rows: [
            [
              '`statusPage.enabled`, `.replicas`, `.httpPort`, `.metricsPort`, `.logLevel`',
              '`true`, `2`, `8080`, `9090`, `info`',
              'Public status renderer.',
            ],
            [
              '`statusPage.baseUrl`',
              'Empty',
              'Passed as `STATUS_PAGE_BASE_URL`: the public origin used for status pages\' canonical links, `og:url`, feed and summary links, and push deep links (a page with a verified [custom domain](/docs/status-pages/#custom-domains) uses that domain instead). Empty omits the canonical link and `og:url` and keeps the other links root-relative. Also rendered into the API, which refuses its host as a custom domain and hands it to the operator UI for its status-page links and template preview, and into the frontend, for that preview\'s CSP.',
            ],
            [
              '`statusPage.cnameTarget`',
              'Empty (host of `baseUrl`)',
              'Host every status page [custom domain](/docs/status-pages/#custom-domains) must CNAME to (`STATUS_PAGE_CNAME_TARGET` on the API). Empty uses the host of `statusPage.baseUrl`; with both empty, custom domains are off.',
            ],
            [
              '`statusPage.customDomains`',
              '`[]`',
              'One `{host, tlsSecretName}` per custom domain. With `ingress.enabled` the chart renders an Ingress per domain (`<release>-sp-<host>`) routing `/` to the status-page service, with the domain\'s TLS Secret and `ingress.className`/`ingress.annotations`. The render fails for an entry without `host` or `tlsSecretName`, a host also in `ingress.hosts`, a host listed twice, or custom domains without any platform host (`baseUrl`, `ingress.hosts` or `platformHosts`). Each host must also be added and verified on its page in the UI; until then, and after it fails or is removed there, its Ingress answers only not-found.',
            ],
            [
              '`statusPage.customDomainsClusterIssuer`',
              'Empty',
              'cert-manager ClusterIssuer set as `cert-manager.io/cluster-issuer` on the custom-domain Ingresses, so cert-manager issues each domain\'s certificate into its `tlsSecretName`; it replaces an issuer named in `ingress.annotations` there. Empty: no annotation of its own (provide the Secrets yourself, or put the issuer in `ingress.annotations`).',
            ],
            [
              '`statusPage.platformHosts`',
              '`[]`',
              'Hosts that serve every page under `/public/status/`, besides `statusPage.baseUrl`\'s host and `ingress.hosts` (all three rendered as `STATUS_PAGE_PLATFORM_HOSTS`). Any other public hostname routed to the status service gets a verified custom domain\'s page or not found. Add the name of any proxy of your own that serves status pages.',
            ],
            [
              '`statusPage.trustForwardedHost`',
              '`false`',
              '`STATUS_PAGE_TRUST_FORWARDED_HOST`: match custom domains on `X-Forwarded-Host` instead of `Host`, believed only from `trustedProxyCIDRs` peers. Only for a proxy in front of the Ingress that rewrites `Host`.',
            ],
            [
              '`statusPage.service.*`',
              'ClusterIP, port 8080, null NodePorts',
              'Public/metrics NodePorts may be fixed only when using NodePort.',
            ],
            [
              '`frontend.enabled`, `.replicas`, `.httpPort`',
              '`true`, `2`, `3000`',
              'Next.js deployment.',
            ],
            [
              '`frontend.apiUrl`, `.statusPageUrl`, `.apiProxyTarget`',
              '`/api`, empty, auto in-cluster API',
              '`apiUrl` is a build-time public variable in Next.js, so a runtime value cannot change the published image. `statusPageUrl` is deprecated and ignored: the UI takes the status-page origin from `statusPage.baseUrl` at runtime (through `GET /api/v1/auth-context`). The proxy target is runtime server-side.',
            ],
            [
              '`frontend.image.*`',
              'Dedicated frontend repository, empty tag (`image.tag`, then the chart’s `appVersion`), IfNotPresent, no secrets',
              'Pin tag. Global pull policy currently masks the frontend-specific pull policy.',
            ],
            [
              '`frontend.service.*`',
              'ClusterIP, port 3000',
              'Frontend Service settings.',
            ],
            [
              '`ingress.enabled`, `.className`, `.annotations`, `.hosts`, `.tls`',
              'Disabled; nginx; example frontend and status hosts',
              'The current routing template gives `/` to frontend and `/api` to API; see warning below. One Ingress per host, each its own YAML document.',
            ],
            [
              '`trustedProxyCIDRs`',
              '`[]`',
              'CIDRs or IPs of your ingress controller or load balancer, rendered as `TRUSTED_PROXY_CIDRS` into the API and status-page. Only these peers’ forwarding headers resolve [client IPs](/docs/security/#audit-proxy-trust) for audit records, sessions and rate limits. The bundled ingress routes `/api` straight to the API, so with an ingress set this to the ingress controller’s pod CIDR: empty makes every request come from the ingress pod, a private peer, so the API rate limit applies per credential only and sign-in, anonymous calls and failed credentials are not limited per address ([what is limited where](/docs/security/#edge-controls)). The install notes warn when the ingress is on and this is empty.',
            ],
            [
              '`security.hstsMaxAge`, `.apiRateLimitPerMinute`, `.apiRateLimitBurst`, `.apiAllowedOrigins`',
              'automatic (one year with `ingress.tls`, else off), `600`, `120`, `[]`',
              '[Security headers and the API rate limit](/docs/security/#edge-controls), rendered into the API (all four) and status-page (HSTS). `appBaseURL` also reaches the status-page, whose CSP lets the operator UI frame the template preview.',
            ],
            [
              '`serviceAccount.create`, `.annotations`, `.name`',
              '`true`, `{}`, empty',
              'Workload service account selection.',
            ],
            [
              '`podAnnotations`',
              'Prometheus scrape on port 9090 at `/metrics`',
              'Applied to workloads; verify API metrics reachability because API serves metrics on its HTTP listener.',
            ],
            [
              '`podSecurityContext`',
              'fsGroup/runAsUser 1000; non-root',
              'Pod-level identity defaults.',
            ],
            [
              '`securityContext`',
              'No privilege escalation; drop all capabilities; writable root filesystem',
              'Container hardening defaults. Read-only root remains disabled.',
            ],
          ],
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'The example status host does not route / to the status service',
          text:
            'The ingress template always routes `/` to frontend and `/api` to API. Only additional paths other than `/` and `/api` are sent to status-page. A second host with path `/`, as shown in default values, therefore serves the frontend. Use a dedicated ingress/resource or repair the template for a status-site root host.',
        },
      ],
    },
    {
      id: 'helm-values-local-ai',
      title: 'Helm values: local AI',
      intro:
        'The chart deploys the bundled CPU inference service by default and configures only the API and the platform worker to call it. The alerter never calls it and receives only the `LOCAL_AI_DISABLED` and `AI_TRIAGE_ENABLED` kill switches; scheduler, status page and location workers never receive `LOCAL_AI_*`.',
      blocks: [
        {
          type: 'table',
          columns: ['Value', 'Default', 'Meaning'],
          rows: [
            ['`localAI.enabled`', '`true`', 'Deploy `<release>-local-ai` (Deployment, ClusterIP Service on 8090, NetworkPolicy). `false` without `externalUrl` renders `LOCAL_AI_DISABLED=true` on API, worker and alerter, which overrides every workspace setting (on the alerter it stops suspected-cause follow-ups).'],
            ['`localAI.externalUrl`', 'Empty', 'An operator-run service speaking the same `/v1/decisions` protocol. Requires `enabled=false` and an explicit token; must be `http(s)://host[:port]` with no path, query or credentials. Each rule fails the render.'],
            ['`localAI.image.repository`, `.tag`, `.pullPolicy`', 'Empty: `<image.repository>-local-ai`, `image.tag` (then the chart’s `appVersion`), `global.imagePullPolicy`', 'The image carries the model weights and runs offline. A private registry needs `image.pullSecrets`, which this pod also uses.'],
            ['`localAI.threads`', '`4`; 1–4', '`LOCAL_AI_THREADS`. Keep it at or below the CPU limit; the model is CPU-validated at 4.'],
            ['`localAI.queueCapacity`', '`4`; 1–32', '`LOCAL_AI_QUEUE_CAPACITY`: batches waiting behind the executing one before 429.'],
            ['`localAI.queueTimeoutSeconds`', '`60`; 1–300, below `timeoutSeconds`', '`LOCAL_AI_QUEUE_TIMEOUT_SECONDS`: how long a waiting batch waits for the executing one before 429. A full 50-decision batch takes about 15–20 s on 4 threads. The render fails unless it is lower than `localAI.timeoutSeconds`, so a queued caller gets a retryable 429 before its own client gives up.'],
            ['`localAI.maxInferenceSeconds`', '`120`; 1–600', '`LOCAL_AI_MAX_INFERENCE_SECONDS`: a batch running longer is wedged; `/healthz` answers 503 and the liveness probe restarts the pod.'],
            ['`localAI.timeoutSeconds`', '`90`; 1–300', '`LOCAL_AI_TIMEOUT_SECONDS` on API and worker.'],
            ['`localAI.triageEnabled`', '`true`', '`AI_TRIAGE_ENABLED` on the platform worker, the alerter and the API. `false` stops new [alert triages](/docs/alerting/#ai-triage) (queued ones drain as skipped) and every suspected-cause follow-up, whatever the workspace settings say, and SLA reports then list no alert as Triage pending.'],
            ['`localAI.resources`', '1 CPU/2Gi request; 4 CPU/4Gi limit', 'One process, one replica, `Recreate` strategy, so two copies of the model never run at once during a rollout.'],
            ['`localAI.podSecurityContext`', 'uid/gid 1000, non-root, `RuntimeDefault` seccomp', 'The container also runs with a read-only root filesystem, no privilege escalation, all capabilities dropped, no service-account token and a 64Mi `/tmp`.'],
            ['`localAI.podAnnotations`, `.nodeSelector`, `.tolerations`, `.affinity`', 'Empty', 'Not merged with the top-level values: the top-level scrape annotation names port 9090, while this pod serves `/metrics` on 8090.'],
            ['`localAI.networkPolicy.enabled`, `.extraIngress`', '`true`, `[]`', 'Ingress only from this release’s API and worker pods on 8090, and no egress at all, not even DNS. Add a Prometheus rule through `extraIngress`.'],
            ['`localAI.extraEnv`', '`[]`', 'The only extra environment the pod gets (the top-level `extraEnv` does not reach it). Every `LOCAL_AI_*` setting the service reads has its own value above.'],
            ['`secrets.localAiToken`, `.localAiTokenExistingSecret`, `.localAiTokenExistingSecretKey`', 'Empty, empty, `local_ai_token`', 'Bearer token shared by API, worker and the service; at least 16 characters.'],
          ],
        },
        {
          type: 'paragraph',
          text:
            'The token resolves like every other chart credential: `secrets.localAiTokenExistingSecret`, then the chart-wide `secrets.existingSecret`, then the chart-managed Secret. When chart-managed and left empty, the chart derives it from `secrets.adminJwtSecret` (a SHA-256 over a domain-separated copy) instead of generating a random value, so `helm template` and GitOps renderers produce the same Secret on every render. The derived token is as private as your JWT secret: with the shipped placeholder JWT secret it is a well-known value, and rotating `adminJwtSecret` rotates it, after which API, worker and `local-ai` need a restart together.',
        },
        {
          type: 'list',
          items: [
            'The render fails, asking for `secrets.localAiToken` or an existing Secret, when `localAI.externalUrl` is set (the operator-run service must hold the same token) or when `adminJwtSecret` is empty or supplied by an existing Secret (the chart cannot read it to derive from).',
            'API and worker reference the token as optional, so an existing Secret that predates local AI does not stop them on upgrade: they start and report local AI as not configured correctly. The local AI pod’s reference is required and it waits in `CreateContainerConfigError` until the key exists. The chart’s install/upgrade notes print this warning when `secrets.existingSecret` is set without a per-field token Secret.',
            'Readiness execs the image’s Python against the authenticated `/readyz`, because an `httpGet` probe cannot read the token from a Secret; like the service and the clients, it ignores whitespace around the token. The startup probe allows five minutes for the model to load. Liveness polls `/healthz` every 15 seconds and restarts the pod after three failures, which happens once a batch has run past `maxInferenceSeconds`: a hung inference cannot be cancelled in the process, and with one replica only a restart recovers.',
          ],
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'A NetworkPolicy only works where the CNI enforces it',
          text:
            'Calico, Cilium and similar CNIs enforce the rendered policy. On a CNI without NetworkPolicy support it is accepted and silently ignored, and the bearer token is then the only barrier between other pods and the service. Verify enforcement in your cluster; rendering the object proves nothing.',
        },
      ],
    },
    {
      id: 'external-secrets',
      title: 'Secrets from an external secret manager',
      blocks: [
        {
          type: 'paragraph',
          text:
            'Every credential the chart consumes can come from a Secret you supply instead of a literal in your values file. The chart takes no dependency on any particular tool: External Secrets Operator, the Vault agent injector, sealed-secrets, SOPS, and a hand-written `kubectl create secret` all end at the same place — a Secret in the release namespace — and the chart only ever names it.',
        },
        {
          type: 'paragraph',
          text:
            'Each field resolves its source in a fixed order: its own `<field>ExistingSecret`, then the chart-wide `secrets.existingSecret`, then the Secret the chart renders from your literal values. Sources mix field by field, so an install can keep the JWT chart-managed while the encryption key comes from Vault and the database DSN from a cloud secret store.',
        },
        {
          type: 'code',
          language: 'yaml',
          title: 'Chart-wide: one Secret behind everything',
          code: `secrets:
  # The chart then renders no Secret of its own.
  existingSecret: probara-platform-secrets`,
        },
        {
          type: 'code',
          language: 'yaml',
          title: 'Per field: different stores for different credentials',
          code: `postgresql:
  enabled: false
  existingSecret: rds-probara       # key: postgres_url (override with existingSecretKey)

nats:
  existingSecret: nats-platform     # key: nats_url

secrets:
  adminJwtSecret: "kept-in-the-values-file-for-this-install"
  probaraSecretsKeyExistingSecret: vault-probara
  probaraSecretsKeyExistingSecretKey: encryption_key
  oidcClientSecretExistingSecret: vault-probara

worker:
  locations:
    - name: eu-west
      locationId: "location-uuid-from-probara"
      existingSecret: probara-location-eu-west`,
        },
        {
          type: 'table',
          columns: ['Key', 'Needed when', 'Read by'],
          rows: [
            ['`postgres_url`', 'Always', 'API, scheduler, worker, alerter, status page, migrations job'],
            ['`nats_url`', 'Always', 'API, scheduler, worker, alerter, status page'],
            ['`admin_jwt_secret`', 'Always', 'API'],
            [
              '`probara_secrets_key`',
              'Always in chart-wide mode',
              'API, scheduler, worker, alerter. In chart-wide mode the chart assumes the Secret carries it rather than silently running with at-rest encryption off.',
            ],
            ['`postgresql_username`, `postgresql_password`', '`postgresql.enabled`', 'Embedded PostgreSQL StatefulSet'],
            ['`nats_platform_password`', '`nats.auth.enabled` on the embedded broker', 'Embedded NATS server, as a `--pass` argument substituted by Kubernetes'],
            ['`nats_location_auth_issuer_seed`', '`nats.auth.enabled`', 'API'],
            ['`oidc_client_secret`', '`auth.oidc.enabled`', 'API'],
            ['`local_ai_token`', '`localAI.enabled` or `localAI.externalUrl`', 'API and platform worker (optional reference), local AI pod (required)'],
          ],
        },
        {
          type: 'list',
          items: [
            'Per-field `<field>ExistingSecretKey` values default to the canonical key names above, so a Secret laid out with those names needs no key overrides.',
            'A key the chart asks for but the Secret does not carry leaves the pod in `CreateContainerConfigError`. That is deliberate: a missing encryption key should stop a rollout, not quietly disable encryption.',
            'Helm cannot read Secrets, so it cannot assemble a URL around a value it does not have: `postgresql.auth.existingSecret` needs the DSN externalized too, and `nats.auth.platformPasswordExistingSecret` needs the broker URL externalized. Either the matching per-field reference or the chart-wide `secrets.existingSecret` satisfies that; setting neither fails the render with that explanation.',
            'The Secret must exist before the pods start. With External Secrets Operator, that means the ExternalSecret must have synced — the migrations Job runs as a `post-install`/`pre-upgrade` hook and needs `postgres_url` at that moment, which on an upgrade is before any other manifest changes. When the chart composes `postgres_url` itself, the Job reads it from its own hook Secret rendered from the upgrade\'s values, so a DSN changed in the same upgrade is the one migrated.',
            'Rotating a value in the Secret does not restart the workloads; the chart sets no checksum annotation. Restart the affected Deployments yourself after a rotation.',
            'Rotation keys (`PROBARA_SECRETS_KEY_V2` and higher) have no dedicated value and go through the top-level `extraEnv`, which accepts a `valueFrom.secretKeyRef` entry like any Kubernetes EnvVar.',
          ],
        },
      ],
    },
    {
      id: 'external-database-nats',
      title: 'External PostgreSQL and NATS',
      blocks: [
        {
          type: 'code',
          language: 'yaml',
          title: 'External infrastructure values',
          code: `postgresql:
  enabled: false
  externalUrl: "postgres://probara:REDACTED@postgres.example.internal:5432/probara?sslmode=require"

nats:
  enabled: false
  externalUrl: "tls://probara-platform:REDACTED@nats.example.internal:4222"

api:
  publicBaseURL: "https://probara.example.com"
  # Set only if private locations can reach this broker address.
  publicNatsURL: "tls://nats.example.com:4222"`,
        },
        {
          type: 'list',
          items: [
            'Use TLS certificate verification for both PostgreSQL and NATS. Do not copy the example with `sslmode=disable` into production.',
            'Provision JetStream storage for `CHECK_JOBS`, `CHECK_RESULTS`, alert, notification, and AI workloads.',
            'Keep the platform NATS credential separate from per-location credentials and restrict broker/network access.',
            'External URLs written as literals live in your values file. Point `postgresql.existingSecret` and `nats.existingSecret` at Secrets instead to keep them out of it — either way the chart reads both URLs from a Secret at runtime, never from a PodSpec.',
            'Test migrations against a backup before changing application versions.',
          ],
        },
      ],
    },
    {
      id: 'private-location-workers',
      title: 'Deploy private-location workers',
      blocks: [
        {
          type: 'paragraph',
          text:
            'A private-location worker needs only an authenticated NATS endpoint, its location UUID, and its location credential. It must not receive direct PostgreSQL access. Generate deploy information in the [Locations UI/API](/docs/locations/#create-and-deploy) after NATS authorization is configured.',
        },
        {
          type: 'code',
          language: 'yaml',
          title: 'In-cluster Helm location fleet',
          code: `worker:
  locations:
    - name: eu-west
      locationId: "location-uuid-from-probara"
      credential: "generated-location-credential"
      natsUrl: "tls://location-id:credential@nats.example.com:4222"
      # Or replace both with a Secret in the release namespace:
      #   existingSecret: probara-location-eu-west
      #   natsUrlKey: nats_url          # default
      #   credentialKey: credential     # default
      replicas: 1
      concurrency: "10"
      meshService:
        enabled: true
        type: LoadBalancer
        annotations:
          service.beta.kubernetes.io/aws-load-balancer-internal: "true"`,
        },
        {
          type: 'list',
          items: [
            'Use a DNS-safe unique `name`; each entry creates a separate Deployment.',
            'Set `existingSecret` on an entry to take `natsUrl` and `credential` from a Secret instead of the values file; the literals are then no longer required and no location credential appears in the PodSpec.',
            'The chart does not expose HTTP egress policy; provide `HTTP_BLOCK_PRIVATE_IPS` and `HTTP_ALLOWED_CIDRS` through extra environment configuration, and keep any allowlist limited to networks that location is explicitly trusted to monitor.',
            'Expose the mesh echo endpoint only on private inter-location networks.',
            'For locations outside the Kubernetes cluster, use the generated container/deployment snippet rather than granting database access.',
            'The embedded NATS Service is ClusterIP-only. For locations outside the cluster, enable the [websocket listener and its Ingress](#nats-websocket), or expose the broker over TLS yourself.',
          ],
        },
      ],
    },
    {
      id: 'ping-sockets',
      title: 'Ping sockets',
      blocks: [
        {
          type: 'paragraph',
          text:
            'Ping monitors send ICMP echoes over unprivileged ("ping") datagram sockets, never raw sockets: the worker needs no `NET_RAW` capability, no root and no setuid binary. Linux opens such a socket only to a process whose group is inside the `net.ipv4.ping_group_range` sysctl. A worker outside it reports every ping check as an `error` that names the sysctl (`ping: this worker may not open unprivileged ICMP sockets; its group must be inside the net.ipv4.ping_group_range sysctl …`); its other checks run as usual.',
        },
        {
          type: 'list',
          items: [
            'Docker and Compose (the base and release files, and the generated private-location `docker run` and Compose snippets): nothing to set. Docker Engine 20.10 and later open the range to every group in each container. Neither file sets the sysctl explicitly, because a container in a user namespace refuses to start with it.',
            'Rootless Docker or Podman, and `userns-remap`: the container cannot set the sysctl, and ping works only if the host\'s own `net.ipv4.ping_group_range` covers the group the worker runs as on the host (for rootless engines, the user\'s subordinate group range). Otherwise ping checks report the error above; widen the host sysctl (`sysctl -w net.ipv4.ping_group_range="0 2147483647"`, persisted in `/etc/sysctl.d`) or run ping monitors from another location.',
            'Helm: `worker.pingGroupRange` (default `"0 2147483647"`, every group) becomes a pod `securityContext.sysctls` entry on the default workers and every `worker.locations` entry; an entry may set its own `pingGroupRange`. It is a namespaced sysctl on the Kubernetes safe list, allowed by the kubelet without flags and by the baseline and restricted Pod Security Standards. If a cluster policy (Gatekeeper, Kyverno, a PodSecurityPolicy) forbids every pod sysctl, the pods would not be admitted: set `worker.pingGroupRange: ""`, and ping then works only where the node runtime already opens the range (containerd 2.x does). An entry in `podSecurityContext.sysctls` wins.',
            'The target goes through the worker\'s [network policy](/docs/security/#ssrf-network-policy): with `HTTP_BLOCK_PRIVATE_IPS=true`, a ping monitor can no longer reach private or loopback addresses outside `HTTP_ALLOWED_CIDRS`.',
          ],
        },
      ],
    },
    {
      id: 'nats-websocket',
      title: 'NATS over websocket for restricted networks',
      blocks: [
        {
          type: 'paragraph',
          text:
            'Many networks allow only outbound HTTPS. The broker can serve a websocket listener (port 8443, plaintext) behind an HTTPS ingress or reverse proxy, so a location worker dials `wss://` on 443 instead of the broker\'s TCP port. Websocket clients go through the same [auth callout](/docs/security/#private-locations-nats) as TCP clients: the listener has no authorization of its own, and a wrong or missing location credential is refused on both.',
        },
        {
          type: 'code',
          language: 'yaml',
          title: 'Helm: websocket listener on its own host',
          code: `nats:
  auth:
    enabled: true          # required before the ingress renders
  websocket:
    enabled: true
    ingress:
      enabled: true
      host: nats.example.com
      tls:
        - secretName: nats-tls
          hosts: [nats.example.com]
# api.publicNatsURL left empty: snippets get wss://nats.example.com`,
        },
        {
          type: 'list',
          items: [
            'To share the UI host, set `nats.websocket.ingress.host` to it and `path: /nats`; the snippets then carry `wss://probara.example.com/nats` and the worker sends that path in its upgrade request.',
            'The default annotations raise ingress-nginx\'s proxy read and send timeouts to an hour: NATS keeps idle connections open between pings, longer than the controller\'s 60 s default. Other controllers need their equivalent.',
            'Release Compose publishes the listener on `127.0.0.1:8443`; front it with a TLS reverse proxy on 443 (it must pass websocket upgrades) and set `PUBLIC_NATS_URL=wss://<host>` in `.env`.',
            'Workers refuse a plain `ws://` URL that carries credentials unless it points at a loopback address; use `wss://`.',
            'Worker image and broker contract move together: the snippets pin the worker to the platform\'s release, so upgrade remote workers when you upgrade the platform.',
          ],
        },
      ],
    },
    {
      id: 'scaling',
      title: 'Scaling and availability',
      blocks: [
        {
          type: 'table',
          columns: ['Component', 'Scaling guidance'],
          rows: [
            [
              'API',
              'Stateless around PostgreSQL/NATS and configured for two chart replicas. Preserve shared JWT/encryption/preview secrets across every replica.',
            ],
            [
              'Scheduler',
              'Chart defaults to one replica. Treat it as a singleton unless the scheduling/retention coordination semantics have been explicitly validated.',
            ],
            [
              'Default worker',
              'Scale manually or enable HPA. Queue consumer semantics distribute work across replicas.',
            ],
            [
              'Location worker',
              'Scale each location independently; every replica consumes only that location’s filtered job subject.',
            ],
            [
              'Alerter',
              'Chart defaults to two replicas, but validate duplicate-evaluation/notification behavior under your policies and NATS mode.',
            ],
            [
              'Status page and frontend',
              'Stateless application replicas; status cache invalidation benefits from NATS updates.',
            ],
            [
              'Local AI',
              'Exactly one replica with one inference process; a restart makes analyses and suggestions wait or fail until it is ready again. Size throughput with `localAI.threads`, `queueCapacity` and CPU limits, not replicas.',
            ],
            [
              'PostgreSQL and NATS',
              'Bundled dependencies are simple single StatefulSets, not production HA operators. Use managed or operator-backed systems for stronger recovery objectives.',
            ],
          ],
        },
      ],
    },
    {
      id: 'migrations-upgrades',
      title: 'Migrations, upgrades, and rollback',
      blocks: [
        {
          type: 'list',
          ordered: true,
          items: [
            '[Back up PostgreSQL](/docs/operations/#backup-restore) and record the running application/chart/image versions.',
            'Render or lint the target chart with production values and inspect Secrets, Services, queue variables, and image tags.',
            'Run the [target migrations](/docs/operations/#database-migrations) against a disposable copy or staging database.',
            'Deploy the migration-compatible application version. The chart migration Job runs first (a `pre-upgrade` hook, below); API startup also runs the shared migrations under the same lock, as a safety net only.',
            'Verify `/readyz`, result ingestion, scheduled and on-demand checks, alert delivery, status invalidation, and private locations.',
            'Roll back application images only when the schema remains backward-compatible. Database migrations are not automatically reversed by `helm rollback`.',
          ],
        },
        {
          type: 'paragraph',
          text:
            'What `helm upgrade` does, in order (a fresh `helm upgrade --install` is an install: the Job then runs after the manifests, once the embedded PostgreSQL exists):',
        },
        {
          type: 'list',
          ordered: true,
          items: [
            'Helm renders the new release and runs its `pre-upgrade` hooks before changing anything. When the chart composes `postgres_url` (no `postgresql.existingSecret` or `secrets.existingSecret`), it first creates a hook Secret holding the DSN built from this upgrade\'s values, because the release\'s own Secret is not updated yet; then it creates the migrations Job and waits for it, within `--timeout` (default 5 minutes; raise it for a large database).',
            'The Job waits for the embedded PostgreSQL Service when there is one (it already exists on an upgrade) and applies every pending migration, under the same advisory lock the API takes when it migrates at startup. Meanwhile the previous release keeps serving, now against the new schema.',
            'If the Job fails or times out, the upgrade stops there: no Deployment, ConfigMap or Secret has changed, the release is marked failed, and the Job is kept for its logs (`kubectl logs -l app.kubernetes.io/component=migrations`). Fix the cause and run `helm upgrade` again; the old Job is replaced.',
            'On success Helm deletes the Job and its Secret, applies the new manifests and the Deployments roll. New pods only ever start against the migrated schema, so nothing is lost or fails for want of a column.',
            'Until the rollout completes, pods of the previous release run against the new schema. Migrations are additive, so they keep working, with the exceptions each release\'s notes name below and in [operations](/docs/operations/#database-migrations): for example an API pod from before recurring maintenance creates a window without an occurrence (repair below), and an API pod from before session families ignores session revocation.',
          ],
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'When the pre-upgrade migration cannot run',
          text:
            'The Job runs before the upgrade creates anything, so it needs what the previous release already has. An upgrade that switches from an external database to the embedded PostgreSQL (`postgresql.enabled`) or renames the release\'s objects (`fullnameOverride`) leaves it waiting for a database that does not exist yet, until the upgrade times out with nothing changed: apply that change with `migrations.enabled=false` (the API still migrates at startup), or run `migrate` against the database first, then upgrade again with the Job on. Turning on or renaming the ServiceAccount (`serviceAccount.create`, `.name`) in the same upgrade is safe: the Job runs under none of the release\'s and mounts no API token. An existing Secret must carry the new `postgres_url` before the upgrade starts (let External Secrets sync first). Changing the embedded PostgreSQL password in values does not change the running database\'s, so the Job is refused and the upgrade stops before any change. `helm template | kubectl apply` ignores hook annotations and applies the Job together with everything else: run the migrations first. Flux runs Helm itself, hooks included.',
        },
        {
          type: 'paragraph',
          text:
            'Argo CD (not tested here): it maps the Job\'s combined `post-install,pre-upgrade` hook to both PreSync and PostSync, so it would run before the embedded PostgreSQL exists on a first sync and twice on every later one. Set `migrations.enabled=false` and run the migrations as your own Job in an earlier sync wave than the workloads; the API\'s startup migration remains the safety net.',
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'A Helm rollback is not a database rollback',
          text:
            'The migration hook changes shared PostgreSQL state. Keep backups and review migration compatibility before upgrading; never assume an application rollback will undo schema or data changes.',
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Rolling back below status page visibility publishes gated pages',
          text:
            'A status-page image older than the release that added [page visibility](/docs/status-pages/#visibility) ignores it and serves every unlisted, password and private page publicly, even while the schema still holds the setting. Do not roll the status service back below that release while such pages exist. The schema migration (`000114`) refuses to roll back while any page is not public; to roll it back, set those pages to public first, deliberately. A refused rollback leaves the migration version marked dirty: run `migrate force 114` and retry after making the pages public.',
        },
        {
          type: 'callout',
          tone: 'info',
          title: 'Upgrading to a release with the NATS websocket listener and pinned worker snippets',
          text:
            'Two chart changes show up on the first upgrade. The embedded NATS pod template now carries a checksum of its `nats.conf`, so installs with `nats.auth.enabled` (or the websocket listener) see the NATS pod restart once; with persistence on, JetStream state survives, and services reconnect on their own after a short broker outage. From then on a broker config change rolls the pod, which is what makes enabling the websocket listener take effect. The generated private-location worker snippets now reference `{image.repository}-worker:{image tag}` instead of the public `:latest` worker, so an install with a mirrored `image.repository` hands remote sites an image from that mirror: make sure they can pull from it, or set `api.locationWorkerImage`.',
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Upgrading to recurring maintenance windows: migrate first, avoid mixed versions',
          text:
            'Maintenance coverage moves to materialized occurrences (migrations 000109 and 000110). Until they have run, new alerter, API and status-page pods fail every query that checks maintenance (alert evaluation, monitor lists, status pages); API pods of the previous release still running after they have run create windows without an occurrence, which cover nothing. The chart\'s migration Job runs them before the rollout, and the release Compose `migrations` service before any service starts; with any other deployment run the migrations first. Keep the rollout short so the old and new API serve side by side as briefly as possible. A window created by an old API pod during the rollout can be repaired once: `INSERT INTO maintenance_window_occurrences (window_id, tenant_id, starts_at, ends_at) SELECT id, tenant_id, starts_at, ends_at FROM maintenance_windows w WHERE recurrence_weekdays IS NULL AND deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM maintenance_window_occurrences o WHERE o.window_id = w.id);`',
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Upgrading to workspace management: migrate first',
          text:
            'Workspace delete (migration 000115 adds `tenants.deleted_at`) is checked by API-key validation, workspace lists and every scheduler, alerter, worker and status-page loop, which read that column directly so the database can plan them well. New pods fail those queries until the migration has run (API keys are refused, checks stop being dispatched), which is why the chart\'s migration Job runs it before the rollout and the release Compose `migrations` service before any service starts; with any other deployment run the migrations first. Pods of the previous release do not read the column and keep working meanwhile. Session sign-in tolerates the old schema and never grants more access because of it.',
        },
        {
          type: 'callout',
          tone: 'info',
          title: 'Upgrading to a release with chain expiry, multi-echo ping and failure capture',
          text:
            'Three check changes apply to existing monitors without a save. Certificate expiry now counts the whole presented chain: every HTTPS, SIP-over-TLS and TLS-wrapped TCP monitor with `tls_min_days_valid` alerts on the earliest expiry among the leaf and the intermediates the server sends (never a trust-store root), so a monitor whose leaf is fine may open a `tls_expiry` alert for an expiring intermediate on its first check; the alert names that certificate and its date. Every ping monitor now sends three echoes 250 ms apart and still fails only when all are lost, so one dropped packet no longer fails it; a monitor with a short timeout gets its echoes squeezed to fit rather than failing, and ping targets now go through the worker\'s network policy, so with `HTTP_BLOCK_PRIVATE_IPS=true` a ping of a private address outside `HTTP_ALLOWED_CIDRS` turns into an `error`. Capacity: a healthy ping holds a worker slot for about half a second and a lost echo for about 1.5 seconds (the gaps plus a 1-second wait for the last reply, never the monitor\'s timeout), where a single echo used to return at once; a fleet running many ping monitors may need more `WORKER_CONCURRENCY` or replicas. Workers need the [ping sysctl](#ping-sockets): the chart sets it, Docker 20.10+ has it, rootless hosts must allow it on the host. Failed HTTP checks now store their redacted response with the result, which grows those rows by up to 16 KiB for the 30 days raw results are kept; list and history reads leave it out.',
        },
        {
          type: 'callout',
          tone: 'warning',
          title: 'Upgrading to status page custom domains: migrate first, and new Ingress objects',
          text:
            'Migration 000119 adds `status_page_domains`, which the new API reads in every status page response (`public_url`) and the new status service reads at start. Run it before the services roll (the `migrate` command or Job against the database, before upgrading the chart, whose own migration Job is a post-upgrade hook); until it has run, new API pods fail status page reads. The chart\'s Ingress template now emits each `ingress.hosts` entry as its own YAML document: earlier charts ran the hosts together, so only the **last** host\'s Ingress existed. An upgrade therefore creates `<release fullname>-<host with dots as dashes>` for every other host — with the default values `<release fullname>-probara-example-com` — which an admission webhook rejects if you created an Ingress for that host by hand, and which makes cert-manager request a certificate if `ingress.annotations` names an issuer. Delete hand-made duplicates first, or remove those hosts from `ingress.hosts`. The status service now also serves its pages only on its platform hosts (`statusPage.baseUrl`, `ingress.hosts`, `statusPage.platformHosts`): add any other hostname you route to it to `statusPage.platformHosts` (`STATUS_PAGE_PLATFORM_HOSTS`).',
        },
        {
          type: 'callout',
          tone: 'info',
          title: 'Upgrading from 1.0.x: AI is local and on by default',
          text:
            'The external LLM path is gone: `LLM_*` variables and workspace provider settings are no longer read (the old columns stay for rollback), and workspaces without an explicit AI setting are enabled. The chart now deploys `<release>-local-ai` (1 CPU/2 GiB request) and wires API and worker to it (the alerter gets only its kill switches); with `secrets.existingSecret`, add a `local_ai_token` key (see [local AI values](/docs/deployment/#helm-values-local-ai)). Deployments that do not use this chart need the `probara-local-ai` workload plus `LOCAL_AI_URL` and `LOCAL_AI_TOKEN` on API and worker, or `LOCAL_AI_DISABLED=true` on API, worker and alerter; otherwise analyses and alert triages fail with local AI reported unavailable, while alerting and paging are unaffected. Set `localAI.enabled=false` to opt out.',
        },
      ],
    },
    {
      id: 'known-chart-gaps',
      title: 'Current Helm packaging gaps',
      blocks: [
        {
          type: 'table',
          columns: ['Gap', 'Operational impact'],
          rows: [
            [
              'No shared browser-artifact storage',
              'API replicas cannot reliably serve artifacts produced on worker filesystems.',
            ],
            [
              '`initialApiKey` is unused',
              'The chart Secret carries a credential that authentication never recognizes; the install notes point to the first-administrator form instead.',
            ],
            [
              'Public Next variables are runtime-only',
              'Prebuilt frontend client links may retain build-time values.',
            ],
            [
              'API metrics Service points to an inactive separate port',
              'API actually serves `/metrics` on its HTTP listener.',
            ],
            [
              'Status-root ingress routes to frontend',
              'Default second-host example does not publish the status service at `/`.',
            ],
            [
              '`global.imageRegistry` and generic ConfigMap are unused',
              'Changing them does not alter workload behavior.',
            ],
            [
              'Embedded NATS is ClusterIP-only by default',
              'Private locations outside the cluster need the [websocket Ingress](#nats-websocket) (`nats.websocket.*`) or a TLS exposure you add yourself.',
            ],
            [
              'Local AI accuracy is measured on a controlled corpus only',
              'The shipped checkpoint passed its CPU release gates on synthetic scenarios whose labels come from the same rules that guard its answers, so no real-world accuracy is claimed. The `-local-ai` image is published only on a release tag, and only from a release-approved checkpoint. `docs/local-ai-validation.md` in the repository records the results and their limits.',
            ],
            [
              'Local AI is a single replica',
              'No HA for inference; analyses retry on the worker and then fail with a retry action while the pod restarts.',
            ],
            [
              'NetworkPolicy enforcement depends on the CNI',
              'Without an enforcing CNI the local AI service is reachable from any pod that holds the token.',
            ],
          ],
        },
        {
          type: 'callout',
          tone: 'info',
          title: 'Treat gaps as release criteria',
          text:
            'These are verified behaviors of the current dev state, not recommended architecture. Resolve the gaps relevant to your installation or maintain explicit downstream chart patches; do not assume undocumented values will be forwarded.',
        },
      ],
    },
    {
      id: 'production-checklist',
      title: 'Production checklist',
      blocks: [
        {
          type: 'list',
          items: [
            'Pin immutable backend, frontend, local AI, collector, migration, PostgreSQL, and NATS versions.',
            'Use managed/HA PostgreSQL and NATS or define tested backup and restore objectives for embedded state.',
            'Configure HTTPS, a correct `PUBLIC_BASE_URL` (`api.publicBaseURL`; an `https://` value also turns on `ADMIN_COOKIE_SECURE` in the chart), and [trusted proxies](/docs/security/#audit-proxy-trust) (`trustedProxyCIDRs`) so client IPs, rate limits and HSTS see the real client.',
            'Use stable random JWT, encryption, local AI token, OIDC, preview, SMTP, webhook, database, and NATS secrets, sourced [from your secret manager](#external-secrets) rather than written into the values file.',
            'Confirm the cluster CNI enforces the [local AI NetworkPolicy](#helm-values-local-ai), or isolate the service another way.',
            'Align every NATS stream, subject, consumer, and status-update subject across services.',
            'Keep [private-destination blocking](/docs/security/#ssrf-network-policy) enabled and allow only narrowly scoped CIDRs.',
            'Share or externalize synthetic-browser artifact storage.',
            'Provide secure TLS/WSS NATS exposure before enabling remote private locations.',
            'Correct ingress routing and verify browser client URLs in the built frontend image.',
            'Scrape the listeners that actually serve `/metrics`; alert on readiness failures, result-ingest errors, queue backlog, and migration failure.',
            'Run the complete [verification suite](/docs/security/#security-verification) and a restore drill before launch.',
          ],
        },
      ],
    },
  ],
};

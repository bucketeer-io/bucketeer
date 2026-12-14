NAMESPACE := default

# For minikube image caching documentation, see: MINIKUBE_CACHING.md

# Self-signed certificate for the local services (Docker Compose and minikube).
# Local development material only: the pair is gitignored and generated on
# demand by ensure-tls-certificate, never committed.
generate-tls-certificate:
	mkdir -p $(CURDIR)/cert
	openssl req -x509 -nodes -days 36500 -newkey rsa:2048 \
		-keyout $(CURDIR)/cert/tls.key \
		-out $(CURDIR)/cert/tls.crt \
		-subj "/CN=localhost" \
		-config service.config
	chmod 600 $(CURDIR)/cert/tls.key

# Serves TLS from the local PostgreSQL. Self-signed and its own CA, so clients
# can verify it with sslmode=verify-full.
generate-postgres-tls-certificate:
	mkdir -p $(CURDIR)/cert
	openssl req -x509 -nodes -days 36500 -newkey rsa:2048 \
		-keyout $(CURDIR)/cert/postgres-tls.key \
		-out $(CURDIR)/cert/postgres-tls.crt \
		-subj "/CN=postgres" \
		-config postgres.config
	chmod 600 $(CURDIR)/cert/postgres-tls.key

# ensure-tls-certificate / ensure-postgres-tls-certificate generate the local
# development certificate pairs only when they are missing, so a fresh clone
# works without manual steps. The *-cert-secret targets below depend on them
# and the root Makefile runs them from docker-compose-setup and deploy-bucketeer
# (ensure-dev-certs). To rotate a pair, delete it and run the setup again.
# Docker Compose bind-mounts the files individually, so containers created
# before a pair was (re)generated keep the old one until they are recreated;
# the notice below says so.
.PHONY: ensure-tls-certificate
ensure-tls-certificate:
	@if [ ! -f $(CURDIR)/cert/tls.key ] || [ ! -f $(CURDIR)/cert/tls.crt ]; then \
		echo "Generating development service TLS certificate in $(CURDIR)/cert..."; \
		$(MAKE) generate-tls-certificate || \
		{ echo "Failed to generate service TLS certificate" >&2; rm -f $(CURDIR)/cert/tls.key $(CURDIR)/cert/tls.crt; exit 1; }; \
		echo "If a Docker Compose stack is already running, recreate it to pick up the new certificate: make docker-compose-down && make docker-compose-up"; \
	else \
		echo "Development service TLS certificate already exists"; \
	fi

.PHONY: ensure-postgres-tls-certificate
ensure-postgres-tls-certificate:
	@if [ ! -f $(CURDIR)/cert/postgres-tls.key ] || [ ! -f $(CURDIR)/cert/postgres-tls.crt ]; then \
		echo "Generating development PostgreSQL TLS certificate in $(CURDIR)/cert..."; \
		$(MAKE) generate-postgres-tls-certificate || \
		{ echo "Failed to generate PostgreSQL TLS certificate" >&2; rm -f $(CURDIR)/cert/postgres-tls.key $(CURDIR)/cert/postgres-tls.crt; exit 1; }; \
		echo "If a Docker Compose stack is already running, recreate it to pick up the new certificate: make docker-compose-down && make docker-compose-up"; \
	else \
		echo "Development PostgreSQL TLS certificate already exists"; \
	fi

generate-oauth:
	mkdir -p ${CURDIR}/$*
	openssl genrsa -out ${CURDIR}/cert/oauth-private.pem 4096
	openssl rsa -in ${CURDIR}/cert/oauth-private.pem -pubout -out ${CURDIR}/cert/oauth-public.pem

service-cert-secret: ensure-tls-certificate
	kubectl config use-context minikube
	kubectl delete secret bucketeer-service-cert --namespace $(NAMESPACE) --ignore-not-found
	kubectl create secret tls bucketeer-service-cert --key ${CURDIR}/cert/tls.key --cert ${CURDIR}/cert/tls.crt --namespace $(NAMESPACE)

# Recreates the Secret, then reconciles a running localenv PostgreSQL with it: the
# StatefulSet copies the Secret into an emptyDir at startup, while the clients
# mount the Secret directly and verify it with sslmode=verify-full, so a server
# still serving an old pair would fail every new connection. The check reads the
# certificate the pod actually serves, so it does not depend on whether this run
# changed the Secret: a restart that failed earlier is retried. It only acts on
# an existing StatefulSet whose pod is running and not terminating. Everything
# else is left alone because the next pod copies the new Secret when it starts:
# a fresh cluster, start-minikube having just deleted the StatefulSet (its pod
# still reports Running while it shuts down), a pod that is still starting. An
# exec that fails counts as unknown and restarts, so the pod is never silently
# left on an old pair.
postgres-cert-secret: ensure-postgres-tls-certificate
	kubectl config use-context minikube
	kubectl delete secret bucketeer-postgres-cert --namespace $(NAMESPACE) --ignore-not-found
	kubectl create secret tls bucketeer-postgres-cert --key ${CURDIR}/cert/postgres-tls.key --cert ${CURDIR}/cert/postgres-tls.crt --namespace $(NAMESPACE)
	@if kubectl get statefulset localenv-postgresql --namespace $(NAMESPACE) >/dev/null 2>&1 && \
		[ "$$(kubectl get pod localenv-postgresql-0 --namespace $(NAMESPACE) -o jsonpath='{.status.phase}/{.metadata.deletionTimestamp}' 2>/dev/null)" = "Running/" ] && \
		! kubectl exec localenv-postgresql-0 --namespace $(NAMESPACE) -c postgresql -- cat /usr/local/certs/postgres/tls.crt 2>/dev/null | cmp -s - $(CURDIR)/cert/postgres-tls.crt; then \
		echo "PostgreSQL is serving an old certificate; restarting it so verify-full clients can connect..."; \
		kubectl rollout restart statefulset/localenv-postgresql --namespace $(NAMESPACE) && \
		kubectl rollout status statefulset/localenv-postgresql --namespace $(NAMESPACE) --timeout=5m; \
	fi

service-token-secret:
	kubectl config use-context minikube
	for service in web api batch subscriber; do \
		kubectl delete secret bucketeer-service-token-$$service --namespace $(NAMESPACE) --ignore-not-found && \
		kubectl create secret generic bucketeer-service-token-$$service \
			--from-file token=${CURDIR}/cert/service-token-$$service --namespace $(NAMESPACE) || exit 1; \
	done

oauth-key-secret:
	kubectl config use-context minikube
	kubectl delete secret bucketeer-oauth-key --namespace $(NAMESPACE) --ignore-not-found
	kubectl create secret generic bucketeer-oauth-key --from-file public.pem=${CURDIR}/cert/oauth-public.pem --from-file private.pem=${CURDIR}/cert/oauth-private.pem --namespace $(NAMESPACE)

# Key used to encrypt stored secrets when global.encryption.type is aead-local.
encryption-key-secret:
	kubectl config use-context minikube
	kubectl delete secret bucketeer-encryption-key --namespace $(NAMESPACE) --ignore-not-found
	kubectl create secret generic bucketeer-encryption-key --from-file key=${CURDIR}/cert/encryption-key --namespace $(NAMESPACE)

# Database URL for the migration job, read through migration.existingSecret in
# manifests/bucketeer/values.dev.yaml. The password is taken from the Secret of
# the local database and percent-encoded, so the URL is never written to the
# repository. Run it after localenv is installed, and again after changing the
# localenv database password; the root Makefile runs it from deploy-bucketeer.
# OPERATIONAL_DB_TYPE is mysql or postgres.
OPERATIONAL_DB_TYPE ?= mysql
.PHONY: migration-db-url-secret
migration-db-url-secret:
	kubectl config use-context minikube
	@set -e; \
	case "$(OPERATIONAL_DB_TYPE)" in \
		mysql) \
			scheme=mysql; user=root; \
			secret=localenv-mysql-secrets; key=mysql-root-password; \
			address="localenv-mysql.$(NAMESPACE).svc:3306/bucketeer";; \
		postgres) \
			scheme=postgres; user=bucketeer; \
			secret=localenv-postgresql-secret; key=postgres-password; \
			address="localenv-postgresql-headless.$(NAMESPACE).svc.cluster.local:5432/bucketeer?sslmode=disable";; \
		*) echo "Unsupported OPERATIONAL_DB_TYPE '$(OPERATIONAL_DB_TYPE)': use mysql or postgres" >&2; exit 1;; \
	esac; \
	pass=$$(kubectl get secret $$secret --namespace $(NAMESPACE) \
		-o go-template="{{ index .data \"$$key\" | base64decode | urlquery }}" | sed 's/+/%20/g'); \
	if [ -z "$$pass" ]; then \
		echo "Could not read $$key from the $$secret Secret. Install localenv first (make start-minikube)." >&2; \
		exit 1; \
	fi; \
	kubectl delete secret bucketeer-migration-db-url --namespace $(NAMESPACE) --ignore-not-found; \
	kubectl create secret generic bucketeer-migration-db-url \
		--from-literal db-url="$$scheme://$$user:$$pass@$$address" --namespace $(NAMESPACE)

# Pre-cache Docker images to persist them across minikube deletions
pre-cache-docker-images:
	@echo "Pre-caching Docker images to survive minikube deletions..."
	@echo "Pulling base minikube image..."
	docker pull gcr.io/k8s-minikube/kicbase:v0.0.47 || echo "Failed to pull kicbase, will be downloaded later"
	@echo "Pulling Kubernetes preload image..."
	docker pull registry.k8s.io/pause:3.10 || echo "Failed to pull pause image"
	@echo "Pulling ingress controller images..."
	docker pull registry.k8s.io/ingress-nginx/controller:v1.12.2 || echo "Failed to pull ingress controller"
	docker pull registry.k8s.io/ingress-nginx/kube-webhook-certgen:v1.5.3 || echo "Failed to pull webhook certgen"
	@echo "Pulling storage provisioner..."
	docker pull gcr.io/k8s-minikube/storage-provisioner:v5 || echo "Failed to pull storage provisioner"
	@echo "Pulling application images..."
	docker pull mysql:8.0 || echo "Failed to pull mysql"
	docker pull postgres:18 || echo "Failed to pull postgres"
	docker pull ghcr.io/bucketeer-io/bigquery-emulator:0.6.6 || echo "Failed to pull bigquery emulator"
	docker pull gcr.io/google.com/cloudsdktool/google-cloud-cli:545.0.0 || echo "Failed to pull cloud-sdk"
	@echo "Docker image pre-caching completed. These images will persist across minikube deletions."

# Smart minikube setup that uses cached images when available
setup-minikube-cached:
	@echo "Setting up minikube with cached images..."
	@$(MAKE) pre-cache-docker-images
	minikube start --memory max --cpus max --cache-images
	minikube addons enable ingress
	kubectl config use-context minikube
	kubectl patch deployment -n ingress-nginx ingress-nginx-controller --type='json' -p='[{"op": "add", "path": "/spec/template/spec/containers/0/args/-", "value":"--enable-ssl-passthrough"}]'
	$(MAKE) postgres-cert-secret
	helm install localenv ../../manifests/localenv

setup-minikube:
	minikube start --memory max --cpus max
	minikube addons enable ingress
	kubectl config use-context minikube
	kubectl patch deployment -n ingress-nginx ingress-nginx-controller --type='json' -p='[{"op": "add", "path": "/spec/template/spec/containers/0/args/-", "value":"--enable-ssl-passthrough"}]'
	$(MAKE) postgres-cert-secret
	helm install localenv ../../manifests/localenv

start-minikube:
	minikube start --memory max --cache-images
	# ensure ingress addon is enabled
	minikube addons enable ingress
	# used to enable ssl-passthrough for nginx ingress container
	kubectl config use-context minikube
	kubectl patch deployment -n ingress-nginx ingress-nginx-controller --type='json' -p='[{"op": "add", "path": "/spec/template/spec/containers/0/args/-", "value":"--enable-ssl-passthrough"}]'
	# Delete old Bitnami StatefulSets if they exist (migration from Bitnami charts)
	# This is needed because selector labels changed from app.kubernetes.io/name: localenv to app.kubernetes.io/name: redis/mysql/postgres
	kubectl delete statefulset localenv-mysql localenv-redis localenv-postgresql -n default --ignore-not-found=true
	# Install or upgrade localenv
	$(MAKE) postgres-cert-secret
	helm list | grep -q localenv && helm upgrade localenv ../../manifests/localenv || helm install localenv ../../manifests/localenv

# Clean Docker cache and volumes (use when troubleshooting or freeing space)
clean-cache:
	@echo "Cleaning Docker cache and persistent volumes..."
	@echo "This will remove all cached images and force fresh downloads next time."
	@read -p "Are you sure? (y/N): " confirm && [ "$$confirm" = "y" ] || exit 1
	@echo "Stopping minikube..."
	-minikube stop 2>/dev/null || echo "Minikube wasn't running"
	@echo "Removing Docker images..."
	docker system prune -a -f
	@echo "Removing persistent volumes..."
	-docker volume rm bucketeer-docker-cache bucketeer-minikube-cache 2>/dev/null || echo "Volumes didn't exist"
	@echo "Cache cleaned! Run 'make pre-cache-docker-images' to rebuild cache."

# Light cleanup - only remove unused Docker images (keeps volumes)
clean-cache-light:
	@echo "Light cleanup: removing unused Docker images only..."
	docker image prune -f
	@echo "Unused images removed. Volumes and cached images preserved."

# Show cache status and disk usage
cache-status:
	@echo "Cache Status"
	@echo "=================="
	@echo "\nDocker Images:"
	docker images --format "table {{.Repository}}\t{{.Tag}}\t{{.Size}}" | head -20
	@echo "\nPersistent Volumes:"
	docker volume ls | grep bucketeer || echo "No bucketeer volumes found"
	@echo "\nDisk Usage:"
	docker system df
	@if command -v minikube >/dev/null 2>&1 && minikube status >/dev/null 2>&1; then \
		echo "\nMinikube Cache:"; \
		minikube cache list || echo "No minikube cache"; \
	fi

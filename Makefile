GO ?= go
GOTOOLCHAIN ?= auto
export GOTOOLCHAIN

# Keep the selected input absolute because go test runs in the package directory.
SCHEME ?= $(CORE_SYSTEM_SCHEME)
ifneq ($(strip $(SCHEME)),)
CHECK_SCHEME := $(if $(filter /%,$(SCHEME)),$(SCHEME),$(CURDIR)/$(SCHEME))
else
CHECK_SCHEME := $(CURDIR)/internal/setup/default_scheme.yaml
endif

.PHONY: scheme proxy-check scheme-prepare scheme-check scheme-lint scheme-validate scheme-test deploy-check deploy
scheme:
	$(GO) run ./cmd/schemegen

# Always render in memory before deployment. Never silently repair stale code.
scheme-lint:
	$(GO) test -count=1 ./cmd/schemegen ./schemelib

scheme-check: scheme-lint
	$(GO) run ./cmd/schemegen -check
	$(GO) test -count=1 ./cmd/schemeprep

MIHOMO ?= $(CURDIR)/.deps/scheme-tools/connectops-mihomo
# The proxy tool is optional and is never installed by this target.
proxy-check: scheme-check
	$(MAKE) -C "$(MIHOMO)" WORKSERVICE="$(CURDIR)" build
	MIHOMO_REPO="$(abspath $(MIHOMO))" $(GO) test -count=1 ./internal/proxyconnector ./cmd/schemegen -run 'Test(ExternalCLI|Registration|Mihomo)'
	$(GO) test -count=1 ./cmd/cored ./internal/apiserver -run 'Test(CodexProxy|Mihomo)'

scheme-prepare: scheme-check
	$(GO) run ./cmd/schemeprep -in "$(SCHEME)" -out "$(OUT)"

scheme-validate: scheme-check
	@set -eu; gh_dir=$$($(GO) list -m -f '{{.Dir}}' github.com/friddle-self-recursive-agent/connectops-gh); \
		test -n "$$gh_dir"; $(GO) run ./cmd/schemegen -tool "$$gh_dir" -check
	$(GO) build ./cmd/cored ./cmd/corectl ./cmd/coredbridge ./cmd/nodeexecute-ops

# Match the scheme-dependent cases, including storage and restart paths.
SCHEME_TESTS := ArchiveServiceSession|ArchiveAgentSession|ArchiveBriefing|SessionLog|W7OwnerChannelsResolver|MirrorSource|ConnectorAuthBridge|ProviderModel|ListModels|Generated|AgentWork|ModelPool|DocsSpecs|WorkflowDocumentEntryFilters|SelectPoolMember
SCHEME_TESTS := $(SCHEME_TESTS)|BuiltinInitializationAndProtection|BuiltinSchemeVersionsAcrossRestart|BuiltinAgentQuestions
SCHEME_TESTS := $(SCHEME_TESTS)|DesignLoopLifecycle|Issue350|SystemLifecycleMatrix|SystemInputPolicy|SchemeMirror|ValidateSpec
SCHEME_TESTS := $(SCHEME_TESTS)|ParseDocChainRefs|IndexDocChainTable|LDAPPortal|DirectorySync|ChatRuntimeDocumentImport|WorkflowAuthoring
SCHEME_TESTS := $(SCHEME_TESTS)|RefreshConnectorDesign|SQLiteCredential|SQLiteUserTokenRefs
SCHEME_TESTS := $(SCHEME_TESTS)|Requires|ValidateRequires|RequireGaps|ProbeRequires|NodeUnits|ExpandNode|Mihomo|CodexProxy|TrustGate|TypedContract|DNSScopedEdit|WorkerManifestMetrics

scheme-test: scheme-validate
	CORE_SYSTEM_SCHEME="$(CHECK_SCHEME)" $(GO) test -count=1 -v ./cmd/cored -run '^TestDeploymentScheme'
	$(GO) test -count=1 ./cmd/coredbridge ./internal/coredbridge ./internal/chatbridge ./internal/refresolve ./internal/docimport ./internal/skill ./internal/schemedecl ./internal/sessionpolicy ./internal/workflowcontract ./internal/metricsystem ./internal/proxyconnector ./internal/ghwatch ./internal/ghcred
	$(GO) test -count=1 ./connectors/aliyunsystemone ./connectors/docsdocs ./connectors/feishu ./connectors/gitfs \
		./connectors/http ./connectors/jev ./connectors/magpie ./connectors/usersysso ./internal/usersys
	$(GO) test -count=1 -run '^Test($(SCHEME_TESTS))' \
		./cmd/cored ./internal/scheme ./internal/setup ./internal/lifecycle ./internal/workflow ./internal/apiserver \
		./internal/contextidx ./internal/repository ./internal/flowbind

deploy-check: scheme-test

# Pass the same explicit instance file to the deployment command.
ifneq ($(strip $(SCHEME)),)
deploy: export CORE_SYSTEM_SCHEME := $(CHECK_SCHEME)
endif
deploy: deploy-check
ifeq ($(strip $(DEPLOY_CMD)),)
	@echo 'Set DEPLOY_CMD to the deployment command, or use make deploy-check for validation only.' >&2
	@exit 2
else
	@$(DEPLOY_CMD)
endif

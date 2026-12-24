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

.PHONY: scheme scheme-prepare scheme-check scheme-validate scheme-test deploy-check deploy
scheme:
	$(GO) run ./cmd/schemegen

# Always render in memory before deployment. Never silently repair stale code.
scheme-check:
	$(GO) run ./cmd/schemegen -check
	$(GO) test -count=1 ./cmd/schemegen ./cmd/schemeprep ./schemelib

scheme-prepare: scheme-check
	$(GO) run ./cmd/schemeprep -in "$(SCHEME)" -out "$(OUT)"

scheme-validate: scheme-check
	$(GO) build ./cmd/cored ./cmd/corectl ./cmd/nodeexecute-ops

scheme-test: scheme-validate
	CORE_SYSTEM_SCHEME="$(CHECK_SCHEME)" $(GO) test -count=1 -v ./cmd/cored -run '^TestDeploymentScheme'
	$(GO) test -count=1 ./internal/sessionpolicy ./internal/workflowcontract ./internal/metricsystem
	$(GO) test -count=1 -run '^Test(Generated|AgentWork|ModelPool|DocsSpecs|WorkflowDocumentEntryFilters|BuiltinInitializationAndProtection|BuiltinSchemeVersionsAcrossRestart|BuiltinAgentQuestions|DesignLoopLifecycle|Issue350|SystemLifecycleMatrix|SystemInputPolicy|SelectPoolMember|SchemeMirror|ValidateSpec)' \
		./cmd/cored ./internal/scheme ./internal/setup ./internal/lifecycle ./internal/workflow ./internal/apiserver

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

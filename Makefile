# hq:begin _setup_makefile/makefile_quality.fragment
.DEFAULT_GOAL := help

# No built-in rules: an unknown target fails instead of make's `.sh` rule
# copying `<target>.sh` to an executable `./<target>`.
MAKEFLAGS += --no-builtin-rules
.SUFFIXES:

# A type's block adds its recipes to TEST_TARGETS and FORMAT_TARGETS, a
# repository a refusal to CLEAN_TARGETS; they are read after every block is,
# hence the second expansion.
.SECONDEXPANSION:
PRE_COMMIT_BIN ?= pre-commit
.PHONY: help install_hooks lint format test clean

help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "; printf "\nterraform-provider-dsm — make targets\n"} \
		/^##@/ {printf "\n\033[1m%s\033[0m\n", substr($$0, 5); next} \
		/^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' \
		$(MAKEFILE_LIST)
	@echo ""

##@ Quality

install_hooks: ## Install the git hooks (the hook types the pre-commit config names)
	@$(PRE_COMMIT_BIN) install

lint: ## Run every linter (pre-commit on all files; the suites run in make test)
	@$(PRE_COMMIT_BIN) run --all-files

format: $$(FORMAT_TARGETS) ## Auto-fix whitespace, end-of-file and the types' formatting
	-@$(PRE_COMMIT_BIN) run trailing-whitespace --all-files
	-@$(PRE_COMMIT_BIN) run end-of-file-fixer --all-files

test: $$(TEST_TARGETS) ## Run the tests of every type the repository declares

clean: $$(CLEAN_TARGETS) ## Remove throwaway scratch and editor leftovers
	@rm -rf .tmp/ ./*.bak ./*.orig
	@echo "Cleaned: .tmp/ *.bak *.orig"
# hq:end
# hq:begin _setup_makefile/makefile_release.fragment
##@ Release

# The release check HQ deploys; a repository names another only by setting RELEASE_TOOL
RELEASE_TOOL ?= $(HOME)/.claude/tools/release.sh
RELEASE_CHECK = [ -f "$(RELEASE_TOOL)" ] || { echo "the release tool is not found: deploy HQ on this machine" >&2; exit 2; }; \
	bash "$(RELEASE_TOOL)"
.PHONY: release

release: ## Check the release (gate, newest changelog section) and print the tag and push commands (changes nothing)
	@$(RELEASE_CHECK)
# hq:end
# hq:begin _std_go/makefile_go.fragment
TEST_TARGETS += test_go
FORMAT_TARGETS += format_go
.PHONY: test_go format_go

test_go:
	@go test -race -shuffle=on ./...

format_go:
	@go tool -modfile=tools/go.mod golangci-lint fmt
# hq:end

##@ Documentation

.PHONY: docs

docs: ## Write the Registry documentation from the schemas, examples and templates
	@go test ./internal/provider -count=1 -run '^TestDocumentationIsCurrent$$' -update

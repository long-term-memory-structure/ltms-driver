.PHONY: build run test race test-unprivileged race-unprivileged counts fmt vet clean tiny cost verify install seam

GO ?= go
BIN := bin

# ─────────────────────────────────────────────────────────────────────────────
# ⚠⚠ THE INSTALL ROOT IS NOT THE SOURCE TREE, AND `-root .` IS GONE.
#
# `driverd` now holds an ISSUED identity for its process lifetime or it does not
# start, and the identity lives in an install root that is root:root 0755 with
# identity/ and var/ inside it — a tree the substrate can traverse but cannot
# create, unlink or rename in. THIS REPOSITORY IS A WORKING TREE OWNED BY THE
# DEVELOPER, so it cannot be that root. `driverd -root .` would refuse to start,
# correctly, because there is no identity/install.json in it.
#
# ⛔ `install` NEEDS sudo, and that is the mechanism rather than an
# inconvenience: chown to 0:0 is EPERM for every process that is not root, so a
# root this user could build unaided would be a root the substrate issued
# itself. The InstallID is minted by cmd/driver-install and by nothing else.
ROOT           ?= /opt/driver/dev
ACCOUNT        ?= $(shell id -un)
PRINCIPAL      ?= $(ACCOUNT)
OPERATOR_GROUP ?= $(shell id -gn)
ISSUER         ?= local
PROMPT         ?= prompts/main.md
LEASE_TTL      ?= 12h
# The installed root's model. It is this install's configuration and not a copy
# of the repository's: change it here, or pass MODEL= on the command line.
MODEL          ?= deepseek:deepseek-v4-flash

build:
	$(GO) build -o $(BIN)/driverd ./cmd/driverd
	$(GO) build -o $(BIN)/driver  ./cmd/driver
	$(GO) build -o $(BIN)/driver-install ./cmd/driver-install

# install ISSUES this installation's identity and then writes the substrate's
# own configuration into the root it made.
#
# ⚠ driver.json is written HERE and not by cmd/driver-install, because the
# installer's plan carries identity/, var/ and the disposition and nothing else:
# the record is the installer's, the configuration is the operator's, and they
# are two files with two owners on purpose.
#
# ⛔ driver.json IS root:<operator group> 0644: ROOT CHANGES IT, WITH sudo. It was
# 0664, and a member of the group set system_prompt_file to var/secrets.txt and
# listen to 0.0.0.0:8178 (measured): the next start served the keys to every
# local user and listened on every address. Everyone may read it; it holds no key.
#
# store_dir, workspace and secrets_file all point INSIDE var/. That is forced by
# the split root rather than chosen — the top of the root is root:root 0755 and
# the daemon cannot make a store there.
#
# ⚠⚠ IT WAS run/ AND IT IS NOW var/. Everything under this directory
# PERSISTS: lease.json, secrets.txt, workspace/ and store/, the append-only DAG.
# Under the FHS run/ means runtime state CLEARED AT BOOT, and that name is what a
# systemd RuntimeDirectory=, a tmpfiles.d rule, a backup glob excluding */run/*
# or an ops cleanup reads before it acts.
#
# ⛔ AN EXISTING INSTALL IS NOT MIGRATED BY THIS TARGET. `make install` on a root
# that already carries run/ creates var/ beside it and leaves the DAG where it
# is; the daemon then refuses to start, naming store_dir, because its boot
# checks that store_dir and workspace are inside var/ (requireInsideMutableHalf). Moving the data is a
# deliberate act by the operator, and it stays one.
install: build
	sudo $(BIN)/driver-install \
	  -root $(ROOT) \
	  -account $(ACCOUNT) \
	  -principal $(PRINCIPAL) \
	  -operator-group $(OPERATOR_GROUP) \
	  -issuer $(ISSUER) \
	  -prompt $(PROMPT)
	printf '%s\n' \
	  '{' \
	  '  "listen": "127.0.0.1:8178",' \
	  '  "store_dir": "var/store",' \
	  '  "workspace": "var/workspace",' \
	  '  "secrets_file": "var/secrets.txt",' \
	  '  "system_prompt_file": "identity/prompts/main.md",' \
	  '  "model": "$(MODEL)",' \
	  '  "identity": {' \
	  '    "principal_name": "$(PRINCIPAL)",' \
	  '    "issuer": "$(ISSUER)",' \
	  '    "lease_ttl": "$(LEASE_TTL)"' \
	  '  }' \
	  '}' | sudo tee $(ROOT)/driver.json > /dev/null
	sudo chown root:$(OPERATOR_GROUP) $(ROOT)/driver.json
	sudo chmod 0644 $(ROOT)/driver.json
	@if [ -f secrets.txt ] && [ ! -f $(ROOT)/var/secrets.txt ]; then \
	  install -m 0600 secrets.txt $(ROOT)/var/secrets.txt; \
	  echo "copied secrets.txt -> $(ROOT)/var/secrets.txt"; \
	fi
	@echo
	@echo "installed. now: make run ROOT=$(ROOT)"

# ⛔ THERE IS NO `test -f $(ROOT)/identity/install.json` GUARD HERE, DELIBERATELY.
# A pre-check in this file would be a SECOND mechanism producing the refusal the
# daemon already produces — two guards, one observable outcome, and a seam that
# had been deleted would still look like it was working from in here. The daemon
# refuses, in its own words, naming the installer: a root with no driver.json
# identity block (one `make install` never made) names `make install`; a root
# with one and no var/ or no identity/install.json names the elevated installer.
run: build
	$(BIN)/driverd -root $(ROOT)

# A 6k window turns a normal conversation into three or four handoffs, which is
# the whole point: lifecycle events you can watch in one sitting.
tiny: build
	$(BIN)/driverd -root $(ROOT) -window 6000

test:
	$(GO) test ./...

# ⚠⚠ race IS NOT `test` WITH A FLAG, AND IT IS HERE BECAUSE Identity.Reverify
# GAVE THIS TREE ITS FIRST MUTABLE IDENTITY.
#
# ident.Identity used to be filled once at Open and never written again, so
# every reader in the process was reading a value nothing could change and the
# detector had nothing to find. Identity.Reverify replaces the LEASE IN FORCE
# while the process runs, and internal/server reads Identity.Record() live on
# every HTTP request — caching it there was rejected, on the record.
#
# ⛔ -count=1 IS LOAD-BEARING. A cached PASS is not a run of the detector: the
# race detector only reports what it OBSERVES, so a test that did not execute
# reports nothing and reports it green.
#
# ★ AND WHAT IT CANNOT SEE, STATED. -race finds unsynchronised ACCESSES that
# actually happened on this run. It cannot see two correctly-locked refreshes
# that interleave so an older verdict lands after a newer one — that is a
# lost-update, not a data race, and TestRefreshesDoNotInterleave is what
# measures it.
race:
	$(GO) test -race -count=1 ./...

# The four tests in cmd/driverd that need an install root and passwordless
# sudo. Without both they fail, by design (see cmd/driverd/seam_test.go's
# installedRoot); with passwordless sudo they perform root operations.
SEAM_TESTS = ^(TestSeamHoldsAnIssuedIdentityForTheProcessLifetime|TestSeamRefusesWhenDriverJSONDisagreesWithTheRecord|TestBootSeatsEveryRuntimeWritePathInsideTheMutableHalf|TestBootRefusesAnUnmigratedConfiguration)$$

# test-unprivileged and race-unprivileged run every test but those four. They
# need no install root and no sudo, never call sudo, and must be green.
test-unprivileged:
	$(GO) test -count=1 -skip '$(SEAM_TESTS)' ./...

race-unprivileged:
	$(GO) test -race -count=1 -skip '$(SEAM_TESTS)' ./...

# counts runs the unprivileged set with -json into bin/test.json and prints how
# many tests passed, failed and skipped, top-level tests and subtests together,
# and go test's exit status. The recipe exits with that status, so a failing run
# fails the target, and make then exits 2 (make's own status for a failed
# recipe), not go test's 1.
counts:
	@mkdir -p $(BIN)
	@$(GO) test -count=1 -json -skip '$(SEAM_TESTS)' ./... > $(BIN)/test.json; rc=$$?; \
	for a in pass fail skip; do printf '%s %s\n' $$a $$(grep -c '"Action":"'$$a'","Package":"[^"]*","Test":' $(BIN)/test.json); done; \
	echo "go test exit status $$rc"; exit $$rc

# seam runs the seam test alone, verbosely, against a root you already have.
# Without DRIVERD_SEAM_ROOT the test installs its own throwaway root with sudo.
# With it, the arms still need passwordless sudo: they replace the root's
# driver.json (root's file) for each arm and put it back. They refuse a root
# whose claim file, var/uspcs.lock, exists (its daemon runs, or was killed):
# stop the root's daemon first.
seam:
	DRIVERD_SEAM_ROOT=$(ROOT) $(GO) test -count=1 -v -run Seam ./cmd/driverd

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

cost: build
	$(BIN)/driver cost

verify: build
	$(BIN)/driver verify

clean:
	rm -rf $(BIN)

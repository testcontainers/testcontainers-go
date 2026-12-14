include ../commons-test.mk

.PHONY: dependencies-scan-modules
dependencies-scan-modules:
	@find . -type f -name Makefile -execdir make dependencies-scan \;

.PHONY: lint-modules
lint-modules:
	@find . -type f -name Makefile -execdir make lint \;

# The batched form makes find return nonzero when a child make fails.
.PHONY: tidy-modules
tidy-modules:
	@find . -type f -name Makefile -execdir sh -c 'exec make tidy' sh {} +

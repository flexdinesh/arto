# 0056 Native development and validation

Accepted 2026-12-21. Amends [0034](0034-compose-validation.md).

Developers use Linux x86-64 and Apple Silicon. Running x86-64 build tools
under emulation on ARM makes timing and failures unreliable.

Select linux/amd64 or linux/arm64 from the host CPU. Require a matching
Linux Docker engine before provisioning, building or running containers.
Keep evidence inspection offline. Pin multi-platform image indexes and
verify the checksum for each native tool download. Run the same Chromium,
race, database, S3 and installer checks on both architectures.

Separate builders, compiled caches, prepared images and validation evidence
by architecture. A pass covers only the tested platform. The release workflow
still cross-compiles the complete archive inventory.

On macOS, Docker runs inside a VM. Publish the dev server on host loopback
and reach Postgres through Compose DNS. Host binaries keep their loopback
database URL. Normal cancellation stops client process groups on both hosts.
Linux also signals clients on abrupt launcher death. On macOS a client may
finish first, then the next slot holder cleans up owned leftovers.

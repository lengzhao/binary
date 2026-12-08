# Changelog

## v0.4.0

- Add a strict codec with canonical validation and bounded type, value, byte,
  depth and logical allocation accounting.
- Reject truncation, noncanonical booleans, byte-array length mismatches,
  trailing data, unsupported types/tags and custom codec hooks before decoding.
- Add platform-independent schemas, payload validation, atomic destination
  updates and an optional pre-work charging callback.
- Add an application-neutral production source bundle for offline builds.
- Preserve existing payload formats and the original package-level APIs.

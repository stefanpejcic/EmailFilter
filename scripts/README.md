# Scripts

- `emailfilter-check.sh` checks one address for Exim, see [Exim](../README.md#exim). Postfix and Proxmox Mail Gateway need no script; they use the built-in [policy service](../README.md#postfix).
- `version.sh` prints the version for builds: the tag on HEAD for releases, otherwise `VERSION-dev.<commit count>`.
- `check-spdx.sh` makes sure every source file has an SPDX license line. CI runs it.

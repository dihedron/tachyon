# Showcases

Complete plays for real jobs. Each is three things at once: an example to read, an integration test of quarterback on the machines of the lab ([`test/lab`](../test/lab)), and a measure of what the language and the operations still miss.

| Showcase | What it does | Judged by |
| --- | --- | --- |
| [`cis-ubuntu-24.04`](cis-ubuntu-24.04) | Hardens Ubuntu 24.04 after the CIS Benchmark, level 1 and 2 | OpenSCAP: all applicable rules of both profiles pass |

`go test ./internal/command/play` checks that every play here loads. Each README says how to run the play against the lab, and records the result.

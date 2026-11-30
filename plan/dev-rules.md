Testing
 - When writing tests, make sure that they pass before completion
 - Don't use the message field on assert or require
 - Only use `t.Run` inside table-driven test loops (iterating over a slice of test cases); otherwise write separate top-level `Test*` functions

General
 - Dont forget to regenerate the mocks
 - Test with make serve-local and you can rebuild with make serve-local-rebuild
 - make format to verify formatting changes
 - go is installed with mise (see mise.toml)
 - AVOID using go run or go build and instead build with docker
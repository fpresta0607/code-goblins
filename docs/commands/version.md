# goblins version

`goblins version [--sha256]`

Print the version.
`--sha256` prints only the SHA-256 of the program that runs, in lowercase hex, which tells apart two builds that print one version, as every source build prints `goblins dev`.
`goblins link add` reads it on another machine to tell whether that machine runs this home's build.

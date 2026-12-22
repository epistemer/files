# files

File storage for apps built on neozp: storing, reading and deleting the files people upload, on local disk or object storage, tied to the records that keep them.

Part of [neozp](https://github.com/epistemer/neozp). Module path
`github.com/epistemer/files`, with the nested modules `files/s3` (an
S3-compatible store), `files/wire` (builds the store from config) and
`files/filesschema` (the cfgx settings).

- [docs/guide.md](docs/guide.md): how to use it.
- [docs/interface.md](docs/interface.md): the contract.
- [.claude/skills/files/SKILL.md](.claude/skills/files/SKILL.md): the skill for coding agents (with a copy for agy in `.agents/skills/files/`).
- [docs/roadmap.md](docs/roadmap.md) and [CHANGELOG.md](CHANGELOG.md).

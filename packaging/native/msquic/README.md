# Static musl MsQuic archive

The two `libmsquic.a` files are extracted from `LightDl 0.4.4-h3-static.3`.
The package identifies its source as `greepar/LightDl` commit
`f16971a5254dacab049c6637ce52dc8d518b5a61` and includes the MsQuic MIT,
OpenSSL Apache-2.0, and .NET MIT notices in `licenses/`.

The archives contain MsQuic, OpenSSL, and the .NET OpenSSL crypto shim. They
are linked into musl NativeAOT node executables with `StaticExecutable=true`;
the `LightDl` NuGet package and its build targets are not used by MoShiro.

The preview package SHA-256 was
`91659183CF593ABE1C214AC18CB7B1B7CD2FB23513C2A871EA8180CB8E226D84`.
Archive SHA-256 values:

| RID | SHA-256 |
| --- | --- |
| `linux-musl-x64` | `5C56E1207ECEEFA990A2048789382CF971C6A0FB46B2C2EF0E7A8EE3F6777FD4` |
| `linux-musl-arm64` | `0AD7ACABF4CE3AA2585C66BE97BF6B955E22F99271D12D7ED107770365C14838` |

using MoShiro.Backend.Application;

namespace MoShiro.Backend.Api;

/// <summary>内嵌在程序里的 CI 发布公钥（<c>packaging/update/release-key.pub.pem</c>）。</summary>
public sealed class EmbeddedReleaseKey : IReleaseKey
{
    public string Pem => InstallScripts.ReleaseKey();
}

namespace MoShiro.Backend.Application;

/// <summary>CI 发布公钥（PEM）：验登记的发布清单。由 Api 层提供（它就是内嵌在程序里的那一把）。</summary>
public interface IReleaseKey
{
    string Pem { get; }
}

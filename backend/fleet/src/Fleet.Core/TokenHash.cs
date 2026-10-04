using System.Security.Cryptography;
using System.Text;

namespace Fleet.Core;

/// <summary>令牌的生成与哈希：服务端只保存 SHA-256，明文只在创建时返回一次。</summary>
public static class TokenHash
{
    public static byte[] Sha256(string token) => SHA256.HashData(Encoding.UTF8.GetBytes(token));

    /// <summary>生成高熵令牌：<c>{prefix}_{43 个 base64url 字符}</c>。</summary>
    public static string NewToken(string prefix)
    {
        Span<byte> random = stackalloc byte[32];
        RandomNumberGenerator.Fill(random);
        return prefix + "_" + Base64Url.Encode(random);
    }

    public static bool FixedTimeEquals(ReadOnlySpan<byte> a, ReadOnlySpan<byte> b) =>
        CryptographicOperations.FixedTimeEquals(a, b);
}

public static class Base64Url
{
    public static string Encode(ReadOnlySpan<byte> data) =>
        Convert.ToBase64String(data).TrimEnd('=').Replace('+', '-').Replace('/', '_');

    public static bool TryDecode(string text, out byte[] data)
    {
        string s = text.Replace('-', '+').Replace('_', '/');
        s = s.PadRight(s.Length + ((4 - (s.Length % 4)) % 4), '=');
        try
        {
            data = Convert.FromBase64String(s);
            return true;
        }
        catch (FormatException)
        {
            data = [];
            return false;
        }
    }
}

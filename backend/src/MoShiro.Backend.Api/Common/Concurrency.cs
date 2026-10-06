using System.Globalization;
using Microsoft.AspNetCore.Http;

namespace MoShiro.Backend.Api;

/// <summary>并发控制：配置类资源返回 ETag（行版本），PATCH/DELETE 支持 If-Match，不匹配时返回 412。</summary>
internal static class Concurrency
{
    public static string ETag(long rowVersion) => "\"" + rowVersion.ToString(CultureInfo.InvariantCulture) + "\"";

    public static void SetETag(HttpContext http, long rowVersion) => http.Response.Headers.ETag = ETag(rowVersion);

    /// <summary>没有 If-Match（或 <c>*</c>）按“最后写入者获胜”处理，返回 null；写成不合法的值返回 -1（一定不匹配）。</summary>
    public static long? ExpectedRowVersion(HttpContext http)
    {
        string? header = http.Request.Headers.IfMatch;
        if (string.IsNullOrWhiteSpace(header) || header.Trim() == "*")
        {
            return null;
        }

        string trimmed = header.Trim().Trim('"');
        return long.TryParse(trimmed, NumberStyles.None, CultureInfo.InvariantCulture, out long version) ? version : -1;
    }
}

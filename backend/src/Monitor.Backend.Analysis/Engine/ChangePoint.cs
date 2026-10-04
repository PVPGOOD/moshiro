namespace Monitor.Backend.Analysis;

/// <summary>变点检测（均值漂移）：找到使前后两段均值差最显著的位置，用来判断 QoS 从什么时候开始限速。</summary>
public static class ChangePoint
{
    /// <summary>
    /// 返回变点的下标（后一段的第一个点），没有显著变点时返回 -1。
    /// 显著性：前后两段的均值差 ≥ <paramref name="minShift"/>，并且每段至少 <paramref name="minSegment"/> 个点。
    /// NaN（缺失）的点会被忽略。
    /// </summary>
    public static int Detect(IReadOnlyList<double> values, double minShift, int minSegment = 3)
    {
        int n = values.Count;
        if (n < 2 * minSegment)
        {
            return -1;
        }

        double[] prefix = new double[n + 1];
        int[] counts = new int[n + 1];
        for (int i = 0; i < n; i++)
        {
            bool valid = !double.IsNaN(values[i]);
            prefix[i + 1] = prefix[i] + (valid ? values[i] : 0);
            counts[i + 1] = counts[i] + (valid ? 1 : 0);
        }

        int best = -1;
        double bestScore = 0;
        for (int k = minSegment; k <= n - minSegment; k++)
        {
            int leftN = counts[k];
            int rightN = counts[n] - counts[k];
            if (leftN < minSegment || rightN < minSegment)
            {
                continue;
            }

            double shift = Math.Abs(((prefix[n] - prefix[k]) / rightN) - (prefix[k] / leftN));
            double score = shift * Math.Sqrt((double)leftN * rightN / (leftN + rightN));
            if (shift >= minShift && score > bestScore)
            {
                bestScore = score;
                best = k;
            }
        }

        return best;
    }

    /// <summary>
    /// 第一次显著跳变：第一个比之前所有点的最大值还高出 <paramref name="minJump"/> 的点的下标；没有则返回 -1。
    /// 用于码率阶梯：“从哪一档开始限速”是第一次出现丢包跳变的那一档，而不是均值差最大的分割点。
    /// </summary>
    public static int FirstJump(IReadOnlyList<double> values, double minJump)
    {
        double max = double.NegativeInfinity;
        for (int i = 0; i < values.Count; i++)
        {
            if (double.IsNaN(values[i]))
            {
                continue;
            }

            if (i > 0 && !double.IsNegativeInfinity(max) && values[i] - max >= minJump)
            {
                return i;
            }

            max = Math.Max(max, values[i]);
        }

        return -1;
    }
}

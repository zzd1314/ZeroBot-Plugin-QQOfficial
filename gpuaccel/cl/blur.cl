// Separable gaussian blur kernel, mathematically mirroring disintegration/imaging's
// Blur (effects.go blurHorizontal/blurVertical):
// - each pass treats its input as STRAIGHT (non-premultiplied) RGBA, convolves with
//   RGB pre-multiplied by alpha (wa = a*weight; rgb += rgb*wa), then un-premultiplies:
//   rgb*255/a, alpha a/wsum — exactly like imaging (effects.go: r*1/a, a/wsum);
//   the weights' constant scale cancels in a/wsum and r/a, so unnormalized taps are ok;
// - both passes are edge-aware: out-of-bounds taps are skipped, and wsum only
//   accumulates in-bounds weights, which compensates the missing taps like imaging.

kernel void blurh(
    global const uchar* src, // straight RGBA8, w * h * 4 bytes
    global float* dst,       // straight float4 per pixel, w * h * 4 floats
    uint w, uint h,
    int radius,
    global const float* wts) // radius + 1 symmetric gaussian weights, indexed by abs(i)
{
    uint x = get_global_id(0);
    uint y = get_global_id(1);
    if (x >= w || y >= h) {
        return;
    }

    int lo = max(-radius, -(int)x);
    int hi = min(radius, (int)w - 1 - (int)x);

    float r = 0.0f, g = 0.0f, b = 0.0f, a = 0.0f, wsum = 0.0f;
    for (int i = lo; i <= hi; i++) {
        float wt = wts[(i < 0) ? -i : i];
        wsum += wt;
        uchar4 p = vload4(0, src + ((ulong)y * w + (uint)((int)x + i)) * 4);
        float wa = (float)p.w * wt; // a (0-255) * weight, like imaging
        r += (float)p.x * wa;
        g += (float)p.y * wa;
        b += (float)p.z * wa;
        a += wa;
    }
    float4 o;
    if (a > 0.0f) {
        float k = 1.0f / a; // imaging divides rgb by accumulated alpha only
        o = (float4)(r * k, g * k, b * k, a / wsum); // alpha normalized by wsum
    } else {
        o = (float4)(0.0f, 0.0f, 0.0f, 0.0f);
    }
    vstore4(o, 0, dst + ((ulong)y * w + x) * 4);
}

kernel void blurv(
    global const float* src, // straight float4 per pixel, w * h * 4 floats
    global uchar* dst,       // straight RGBA8, w * h * 4 bytes
    uint w, uint h,
    int radius,
    global const float* wts) // radius + 1 symmetric gaussian weights, indexed by abs(i)
{
    uint x = get_global_id(0);
    uint y = get_global_id(1);
    if (x >= w || y >= h) {
        return;
    }

    int lo = max(-radius, -(int)y);
    int hi = min(radius, (int)h - 1 - (int)y);

    float r = 0.0f, g = 0.0f, b = 0.0f, a = 0.0f, wsum = 0.0f;
    for (int i = lo; i <= hi; i++) {
        float wt = wts[(i < 0) ? -i : i];
        wsum += wt;
        float4 p = vload4(0, src + ((ulong)(uint)((int)y + i) * w + x) * 4);
        float wa = p.w * wt;
        r += p.x * wa;
        g += p.y * wa;
        b += p.z * wa;
        a += wa;
    }
    float4 o;
    if (a > 0.0f) {
        float k = 1.0f / a;
        o = (float4)(r * k, g * k, b * k, a / wsum);
    } else {
        o = (float4)(0.0f, 0.0f, 0.0f, 0.0f);
    }
    uchar4 q = convert_uchar4_sat_rte(o);
    vstore4(q, 0, dst + ((ulong)y * w + x) * 4);
}

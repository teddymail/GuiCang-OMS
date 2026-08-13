package aliyun

import "testing"

func TestInternalEndpoint(t *testing.T) {
	p, err := New(Options{AccessKey: "ak", SecretKey: "sk", RegionID: "oss-cn-hangzhou", Internal: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.bucketEndpoint("mybucket"); got != "mybucket.oss-cn-hangzhou-internal.aliyuncs.com" {
		t.Fatalf("internal endpoint = %q", got)
	}

	pub, err := New(Options{AccessKey: "ak", SecretKey: "sk", RegionID: "oss-cn-hangzhou"})
	if err != nil {
		t.Fatal(err)
	}
	if got := pub.bucketEndpoint("mybucket"); got != "mybucket.oss-cn-hangzhou.aliyuncs.com" {
		t.Fatalf("public endpoint = %q", got)
	}

	// A fully-qualified region (already contains ".") is never rewritten.
	fq, err := New(Options{AccessKey: "ak", SecretKey: "sk", RegionID: "oss-cn-hangzhou-internal.aliyuncs.com", Internal: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := fq.bucketEndpoint("mybucket"); got != "oss-cn-hangzhou-internal.aliyuncs.com" {
		t.Fatalf("fq endpoint = %q", got)
	}
}

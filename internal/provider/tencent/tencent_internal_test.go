package tencent

import "testing"

func TestInternalBucketURL(t *testing.T) {
	p, err := New(Options{SecretID: "id", SecretKey: "sk", Region: "ap-guangzhou", Internal: true})
	if err != nil {
		t.Fatal(err)
	}
	u, err := p.bucketURL("mybucket")
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "mybucket.cos.ap-guangzhou.tencentcos.cn" {
		t.Fatalf("internal host = %q", u.Host)
	}

	pub, err := New(Options{SecretID: "id", SecretKey: "sk", Region: "ap-guangzhou"})
	if err != nil {
		t.Fatal(err)
	}
	u, err = pub.bucketURL("mybucket")
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "mybucket.cos.ap-guangzhou.myqcloud.com" {
		t.Fatalf("public host = %q", u.Host)
	}

	// Custom domain wins over the internal rewrite.
	cd, err := New(Options{SecretID: "id", SecretKey: "sk", Region: "ap-guangzhou", Internal: true, CustomDomain: "cdn.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	u, err = cd.bucketURL("mybucket")
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "cdn.example.com" {
		t.Fatalf("custom domain host = %q", u.Host)
	}
}

// Command upload 演示使用 fileservice Go SDK（直接导入包）。
//
// 构建/运行：
//
//	cd examples/go/upload
//	go run . -base http://127.0.0.1:8080 -token xxx -bucket demo/demo -file ./some-file.bin
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"fileservice/sdk"
)

func main() {
	base := flag.String("base", "http://127.0.0.1:8080", "gateway base URL")
	token := flag.String("token", os.Getenv("FS_ADMIN_TOKEN"), "admin token")
	bucket := flag.String("bucket", os.Getenv("FS_BUCKET"), "bucket in 'provider/bucket' form, e.g. demo/demo")
	file := flag.String("file", "", "file to upload")
	flag.Parse()
	if *token == "" || *bucket == "" || *file == "" {
		fmt.Fprintln(os.Stderr, "-token, -bucket and -file are required")
		os.Exit(2)
	}
	parts := strings.SplitN(*bucket, "/", 2)
	if len(parts) != 2 {
		fmt.Fprintln(os.Stderr, "-bucket must be 'provider/bucket'")
		os.Exit(2)
	}
	provider, bucketName := parts[0], parts[1]
	key := *file
	if i := strings.LastIndexAny(key, "/\\"); i >= 0 {
		key = key[i+1:]
	}

	c := fileservice.New(*base)
	c.SetToken(*token)
	ctx := context.Background()

	// 分片上传 + 断点续传（传 opts.SessionID 可续传上次会话）
	obj, err := c.Upload(ctx, provider, bucketName, key, *file, fileservice.ChunkedUploadOptions{
		OnProgress: func(done, total int) { fmt.Printf("progress: %d/%d\n", done, total) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "upload:", err)
		os.Exit(1)
	}
	fmt.Printf("uploaded: %s (%d bytes)\n", obj.Key, obj.Size)

	// 签名下载链接（bucket 为私有时必须走签名，链接带有效期）
	u, err := c.MintURL(ctx, provider, bucketName, key, fileservice.MintURLOptions{Download: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, "mint url:", err)
		os.Exit(1)
	}
	fmt.Println("signed url:", u.URL)
}

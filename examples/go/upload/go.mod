module fileservice-example-upload

go 1.22

require fileservice/sdk v0.0.0

// 本地开发指向仓库内的 SDK；发布后删除 replace 并按实际仓库地址改 require 即可
replace fileservice/sdk => ../../../sdk/go

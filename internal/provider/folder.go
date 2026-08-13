package provider

import "strings"

// FolderAgg aggregates a flat prefix listing into one folder level. It
// is used by the in-memory backend; cloud SDKs (Qiniu, OSS, COS) return
// common prefixes natively through their delimiter option.
type FolderAgg struct {
	seen map[string]bool
}

// NewFolderAgg returns an empty aggregator.
func NewFolderAgg() *FolderAgg {
	return &FolderAgg{seen: map[string]bool{}}
}

// Fold consumes one listed object. When the object sits directly under
// prefix it returns false and the caller keeps the object as a file.
// Otherwise the first path segment is collapsed into a synthetic
// directory entry (Key ending with "/") appended to out, and Fold
// returns true. The trailing empty entry some providers emit for a
// prefix itself is silently dropped.
func (a *FolderAgg) Fold(prefix string, obj ObjectInfo, out *[]ObjectInfo) bool {
	rel := strings.TrimPrefix(obj.Key, prefix)
	if rel == "" || rel == "/" {
		return true
	}
	idx := strings.Index(rel, "/")
	if idx < 0 {
		return false
	}
	folder := prefix + rel[:idx+1]
	if a.seen[folder] {
		return true
	}
	a.seen[folder] = true
	*out = append(*out, ObjectInfo{Key: folder, MimeType: "application/x-directory"})
	return true
}

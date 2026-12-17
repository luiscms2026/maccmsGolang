package backup

import (
	"errors"
	"testing"
)

// TestDigestSHA256HexLowercase 锁定 Digest 返回小写十六进制 sha256 与字节长度
// （对象完整性元数据的唯一事实来源，真实 RustFS 适配器复用）。
func TestDigestSHA256HexLowercase(t *testing.T) {
	// sha256("") 是固定已知值。
	emptySum, emptySize := Digest(nil)
	if emptySize != 0 {
		t.Fatalf("empty size = %d, want 0", emptySize)
	}
	if len(emptySum) != 64 {
		t.Fatalf("empty checksum length = %d, want 64", len(emptySum))
	}
	// sha256("abc") 的已知值（小写十六进制）。
	abcSum, abcSize := Digest([]byte("abc"))
	if abcSum != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256(abc) = %s, want known lowercase hex", abcSum)
	}
	if abcSize != 3 {
		t.Fatalf("abc size = %d, want 3", abcSize)
	}
}

// TestMemoryObjectStoreRoundTrip 锁定合成对象存储的写入/读取/删除与故障注入面。
func TestMemoryObjectStoreRoundTrip(t *testing.T) {
	objects := NewMemoryObjectStore()

	if _, err := objects.Get(ctx(), "missing"); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("Get(missing) err = %v, want ErrObjectNotFound", err)
	}
	if err := objects.Put(ctx(), "k", []byte("v")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := objects.Get(ctx(), "k")
	if err != nil || string(got) != "v" {
		t.Fatalf("Get = %q, %v; want v", got, err)
	}
	if err := objects.Delete(ctx(), "k"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if objects.Has("k") {
		t.Fatal("object still present after delete")
	}
	if err := objects.Delete(ctx(), "k"); err != nil {
		t.Fatalf("Delete(missing) = %v, want no-op nil", err)
	}

	// 故障注入面。
	boom := errors.New("boom")
	objects.SetFailPut(boom)
	if err := objects.Put(ctx(), "k2", []byte("x")); !errors.Is(err, boom) {
		t.Fatalf("failPut err = %v, want boom", err)
	}
	if objects.Has("k2") {
		t.Fatal("failed Put must not write")
	}
}

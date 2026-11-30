package fingerprint

import (
	"bytes"
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

func TestComputeFileSmallAndLarge(t *testing.T) {
	small := bytes.Repeat([]byte("a"), 1024)
	fp1, err := ComputeFile(bytes.NewReader(small), int64(len(small)))
	if err != nil {
		t.Fatalf("ComputeFile small: %v", err)
	}

	smallMod := bytes.Repeat([]byte("a"), 1024)
	smallMod[500] = 'b'
	fp2, err := ComputeFile(bytes.NewReader(smallMod), int64(len(smallMod)))
	if err != nil {
		t.Fatalf("ComputeFile smallMod: %v", err)
	}
	if fp1 == fp2 {
		t.Fatalf("expected small file modification in middle to change fingerprint")
	}

	large1 := make([]byte, 300*1024)
	copy(large1, bytes.Repeat([]byte("H"), int(SampleSize)))
	copy(large1[len(large1)-int(SampleSize):], bytes.Repeat([]byte("T"), int(SampleSize)))

	large2 := append([]byte(nil), large1...)
	large2[150*1024] = 'X' // middle byte outside head/tail sample

	fpLarge1, err := ComputeFile(bytes.NewReader(large1), int64(len(large1)))
	if err != nil {
		t.Fatalf("ComputeFile large1: %v", err)
	}
	fpLarge2, err := ComputeFile(bytes.NewReader(large2), int64(len(large2)))
	if err != nil {
		t.Fatalf("ComputeFile large2: %v", err)
	}
	if fpLarge1 != fpLarge2 {
		t.Fatalf("expected head/tail sample fingerprint to match when only middle differs")
	}

	large3 := append([]byte(nil), large1...)
	large3[len(large3)-10] = 'Z'
	fpLarge3, err := ComputeFile(bytes.NewReader(large3), int64(len(large3)))
	if err != nil {
		t.Fatalf("ComputeFile large3: %v", err)
	}
	if fpLarge1 == fpLarge3 {
		t.Fatalf("expected tail change to alter fingerprint")
	}
}

func TestComputeBDMV(t *testing.T) {
	a := []model.BDMVFile{
		{RelPath: "BDMV/STREAM/00001.m2ts", Size: 1000},
		{RelPath: "BDMV/index.bdmv", Size: 20},
	}
	b := []model.BDMVFile{
		{RelPath: "BDMV/index.bdmv", Size: 20},
		{RelPath: "BDMV/STREAM/00001.m2ts", Size: 1000},
	}
	if ComputeBDMV(a) != ComputeBDMV(b) {
		t.Fatalf("expected order-independent BDMV fingerprint")
	}
}

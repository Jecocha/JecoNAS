package finderlib

import "testing"

func TestCompareSemVerAndAnnotate(t *testing.T) {
	if CompareSemVer("1.15.3", "1.16.0") >= 0 {
		t.Fatalf("esperado 1.15.3 < 1.16.0")
	}
	if CompareSemVer("1.16.0+armhf", "1.16.0") != 0 {
		t.Fatalf("esperado 1.16.0+armhf == 1.16.0")
	}
	if CompareSemVer("2.0.0", "1.16.0") <= 0 {
		t.Fatalf("esperado 2.0.0 > 1.16.0")
	}
	devs := []NASDevice{
		{Hostname: "old", Version: "1.15.3"},
		{Hostname: "cur", Version: "1.16.0"},
	}
	AnnotateWithLatestVersion(devs, "v1.16.0")
	if !devs[0].UpdateAvailable || devs[0].LatestAvailable != "1.16.0" {
		t.Fatalf("esperado aviso de actualización en 1.15.3: %+v", devs[0])
	}
	if devs[1].UpdateAvailable {
		t.Fatalf("no se esperaba aviso en versión actual 1.16.0: %+v", devs[1])
	}
}

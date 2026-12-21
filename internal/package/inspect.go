package packaging

import (
	"archive/zip"
	"fmt"
	"io"
	"path"
	"strings"
)
const(maxEntries=10000;maxEntrySize=512<<20;maxTotalSize=2<<30)
func Inspect(packagePath string)error{
	r,err:=zip.OpenReader(packagePath);if err!=nil{return fmt.Errorf("cannot open ACX container: %w",err)};defer r.Close()
	if len(r.File)>maxEntries{return fmt.Errorf("container exceeds maximum entry count (%d)",maxEntries)}
	hasManifest,hasRuntime:=false,false;var total uint64
	fmt.Printf("ACX Container: %s\nFiles: %d\n\n",packagePath,len(r.File))
	for _,f:=range r.File{
		n:=f.Name;c:=path.Clean(n);if n==""||strings.Contains(n,"\\")||path.IsAbs(n)||c=="."||c==".."||strings.HasPrefix(c,"../"){return fmt.Errorf("unsafe path in container: %q",n)}
		if f.UncompressedSize64>maxEntrySize{return fmt.Errorf("entry exceeds maximum uncompressed size: %s",n)};total+=f.UncompressedSize64;if total>maxTotalSize{return fmt.Errorf("container exceeds maximum total uncompressed size")}
		if n=="project/acx.toml"{hasManifest=true};if strings.HasPrefix(n,"runtime/"){hasRuntime=true};fmt.Printf("%-55s %12d bytes\n",n,f.UncompressedSize64)
		rc,err:=f.Open();if err!=nil{return fmt.Errorf("open entry %s: %w",n,err)};_,copyErr:=io.Copy(io.Discard,rc);closeErr:=rc.Close();if copyErr!=nil{return fmt.Errorf("verify entry %s: %w",n,copyErr)};if closeErr!=nil{return closeErr}
	}
	if !hasManifest{return fmt.Errorf("ACX project manifest is missing")};if !hasRuntime{return fmt.Errorf("ACX executable payload is missing")}
	fmt.Println("\nContainer inspection successful.");return nil
}

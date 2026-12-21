package runtime

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	goruntime "runtime"
	"strings"
)
const(maxEntries=10000;maxEntrySize=512<<20;maxTotalSize=2<<30)
func Run(packagePath string)error{
	abs,err:=filepath.Abs(packagePath);if err!=nil{return err};r,err:=zip.OpenReader(abs);if err!=nil{return fmt.Errorf("cannot open ACX container: %w",err)};defer r.Close()
	if len(r.File)>maxEntries{return fmt.Errorf("container exceeds maximum entry count")};temp,err:=os.MkdirTemp("","acx-instance-*");if err!=nil{return err};defer os.RemoveAll(temp)
	var total uint64;var executable string
	for _,f:=range r.File{
		n:=f.Name;c:=path.Clean(n);if n==""||strings.Contains(n,"\\")||path.IsAbs(n)||c=="."||c==".."||strings.HasPrefix(c,"../"){return fmt.Errorf("unsafe package path: %q",n)}
		if f.UncompressedSize64>maxEntrySize{return fmt.Errorf("entry exceeds maximum size: %s",n)};total+=f.UncompressedSize64;if total>maxTotalSize{return fmt.Errorf("container exceeds maximum extraction size")}
		rel:=filepath.FromSlash(n);if !filepath.IsLocal(rel){return fmt.Errorf("unsafe package path: %s",n)};target:=filepath.Join(temp,rel)
		if f.FileInfo().IsDir(){if err:=os.MkdirAll(target,0700);err!=nil{return err};continue};if err:=os.MkdirAll(filepath.Dir(target),0700);err!=nil{return err}
		src,err:=f.Open();if err!=nil{return err};dst,err:=os.OpenFile(target,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if err!=nil{_ = src.Close();return err}
		written,copyErr:=io.Copy(dst,io.LimitReader(src,int64(maxEntrySize)+1));srcErr:=src.Close();dstErr:=dst.Close();if copyErr!=nil{return copyErr};if uint64(written)>maxEntrySize{return fmt.Errorf("entry expanded beyond limit: %s",n)};if srcErr!=nil{return srcErr};if dstErr!=nil{return dstErr}
		if strings.HasPrefix(n,"runtime/")&&!strings.Contains(strings.TrimPrefix(n,"runtime/"),"/"){if executable!=""{return fmt.Errorf("multiple runtime executables")};executable=target}
	}
	if executable==""{return fmt.Errorf("container has no runtime executable")};base:=strings.ToLower(filepath.Base(executable))
	if goruntime.GOOS=="windows"&&!strings.HasSuffix(base,".exe"){return fmt.Errorf("package executable is not compatible with Windows")};if goruntime.GOOS!="windows"&&strings.HasSuffix(base,".exe"){return fmt.Errorf("package executable is not compatible with %s",goruntime.GOOS)}
	if goruntime.GOOS!="windows"{if err:=os.Chmod(executable,0700);err!=nil{return err}}
	cmd:=exec.Command(executable);cmd.Dir=filepath.Join(temp,"project");cmd.Stdout,cmd.Stderr,cmd.Stdin=os.Stdout,os.Stderr,os.Stdin
	fmt.Printf("Starting ACX application (%s/%s)...\n",goruntime.GOOS,goruntime.GOARCH);return cmd.Run()
}

package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)
type Manifest struct{
	Name string `toml:"name"`
	FormatVersion int `toml:"format_version"`
	Description string `toml:"description"`
	Client struct{Enabled bool `toml:"enabled"`} `toml:"client"`
	Server struct{Enabled bool `toml:"enabled"`} `toml:"server"`
}
func ReadManifest(root string)(Manifest,error){
	var m Manifest
	info,err:=os.Stat(root);if err!=nil{return m,fmt.Errorf("cannot access project: %w",err)};if !info.IsDir(){return m,fmt.Errorf("project path is not a directory")}
	meta,err:=toml.DecodeFile(filepath.Join(root,"acx.toml"),&m);if err!=nil{return m,fmt.Errorf("invalid manifest: %w",err)}
	if u:=meta.Undecoded();len(u)>0{return m,fmt.Errorf("manifest contains unknown fields: %v",u)}
	if strings.TrimSpace(m.Name)==""{return m,fmt.Errorf("manifest name is required")};if m.FormatVersion!=1{return m,fmt.Errorf("unsupported format version: %d",m.FormatVersion)}
	if !m.Client.Enabled||!m.Server.Enabled{return m,fmt.Errorf("both client and server must be enabled")}
	return m,nil
}
func Validate(root string)error{
	if _,err:=ReadManifest(root);err!=nil{return err}
	dirs:=[]string{"client/capabilities","client/adapters","client/protocols","server/identity","server/authorization","server/credentials","server/policies","assets"}
	for _,rel:=range dirs{info,err:=os.Lstat(filepath.Join(root,rel));if err!=nil||!info.IsDir(){return fmt.Errorf("missing required directory: %s",rel)}}
	entry:=filepath.Join(root,"client","capabilities","main.go");info,err:=os.Lstat(entry);if err!=nil||!info.Mode().IsRegular(){return fmt.Errorf("missing capability entry point: client/capabilities/main.go")}
	return nil
}

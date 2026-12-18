package main
import ("os";"os/exec";"path/filepath")
// enableVhost127: EL avail==enabled (conf.d) must not self-symlink.
func enableVhost127(avail,enabled string) error {
 if filepath.Clean(avail)==filepath.Clean(enabled) { return nil }
 _=os.Remove(enabled); return os.Symlink(avail,enabled)}
func chmodDirs127(p string){ for d:=p; d!="/"&&d!="."; d=filepath.Dir(d){ _=os.Chmod(d,0755); if filepath.Dir(d)==d {break} } }
func selinuxPort127(port string){ if b,e:=exec.LookPath("semanage");e==nil{ _=exec.Command(b,"port","-a","-t","http_port_t","-p","tcp",port).Run() } }
func restorecon127(p string){ if b,e:=exec.LookPath("restorecon");e==nil{ _=exec.Command(b,"-R",p).Run() } }

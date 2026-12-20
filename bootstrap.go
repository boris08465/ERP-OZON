package main
import("context";"os";"strings";"errors")
func(a *app)bootstrap(ctx context.Context)error{
 var exists bool
 if err:=a.db.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM users WHERE system_admin)`).Scan(&exists);err!=nil || exists{return err}
 login:=strings.ToLower(strings.TrimSpace(os.Getenv("ERP_ADMIN_LOGIN")))
 if login==""{return errors.New("set ERP_ADMIN_LOGIN to create the first administrator")}
 hash,err:=hashPassword(os.Getenv("ERP_ADMIN_PASSWORD"))
 if err!=nil{return err}
 _,err=a.db.Exec(ctx,`INSERT INTO users(login,password_hash,system_admin) VALUES($1,$2,true) ON CONFLICT(login) DO NOTHING`,login,hash)
 return err
}

package main

import (
 "context"
 "crypto/rand"
 "crypto/sha256"
 "crypto/subtle"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "log"
 "mime"
 "net/http"
 "strconv"
 "strings"
 "time"

 "github.com/go-chi/chi/v5"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgconn"
 "golang.org/x/crypto/argon2"
)

type identity struct { ID int64; Login string; System bool }
type identityKey struct{}
type problem struct { status int; message string }
func (p problem) Error() string { return p.message }
func bad(s string) error {return problem{400,s}}
func conflict(s string) error {return problem{409,s}}
var denied = problem{403,"Доступ запрещён"}
var missing = problem{404,"Запись не найдена"}

func reply(w http.ResponseWriter, data any){
 w.Header().Set("Content-Type","application/json; charset=utf-8")
 w.Header().Set("Cache-Control","no-store")
 if err:=json.NewEncoder(w).Encode(data);err!=nil {log.Print(err)}
}
func fail(w http.ResponseWriter,err error){
 var p problem
 var pg *pgconn.PgError
 switch {
 case errors.As(err,&p):
 case errors.Is(err,pgx.ErrNoRows): p=missing
 case errors.As(err,&pg) && pg.Code=="23505": p=problem{409,"Такая запись уже существует"}
 case errors.As(err,&pg) && (pg.Code=="23503" || pg.Code=="23514"): p=problem{400,"Некорректная ссылка или значение"}
 default: log.Print(err); p=problem{500,"Ошибка сервера"}
 }
 w.Header().Set("Content-Type","application/json; charset=utf-8")
 w.Header().Set("Cache-Control","no-store")
 w.WriteHeader(p.status)
 reply(w,map[string]string{"error":p.message})
}

func jsonRequests(next http.Handler) http.Handler {
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  w.Header().Set("X-Content-Type-Options","nosniff")
  w.Header().Set("X-Frame-Options","DENY")
  if r.Method!="GET" && r.Method!="HEAD" {
   media,_,_:=mime.ParseMediaType(r.Header.Get("Content-Type"))
   if media!="application/json" || r.Header.Get("Sec-Fetch-Site")=="cross-site" {fail(w,denied);return}
  }
  next.ServeHTTP(w,r)
 })
}
func read(w http.ResponseWriter,r *http.Request,v any) error {
 d:=json.NewDecoder(http.MaxBytesReader(w,r.Body,1<<20))
 d.DisallowUnknownFields()
 if err:=d.Decode(v);err!=nil{return bad("Некорректные данные запроса")}
 if err:=d.Decode(new(any));err!=io.EOF{return bad("Ожидается один JSON-объект")}
 return nil
}
func actor(r *http.Request) identity {return r.Context().Value(identityKey{}).(identity)}
func (a *app) auth(next http.Handler) http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  token,err:=r.Cookie("erp_session")
  var u identity
  if err==nil {
   digest:=sha256.Sum256([]byte(token.Value))
   err=a.db.QueryRow(r.Context(),`SELECT u.id,u.login,u.system_admin FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.expires_at>now()`,digest[:]).Scan(&u.ID,&u.Login,&u.System)
  }
  if err!=nil {fail(w,problem{401,"Войдите в систему"});return}
  next.ServeHTTP(w,r.WithContext(context.WithValue(r.Context(),identityKey{},u)))
 })
}
func hashPassword(p string) (string,error){
 if len(p)<12 || len(p)>256 {return "",bad("Пароль должен содержать от 12 до 256 байт")}
 salt:=make([]byte,16)
 if _,err:=rand.Read(salt);err!=nil{return "",err}
 hash:=argon2.IDKey([]byte(p),salt,3,64*1024,2,32)
 b:=base64.RawStdEncoding
 return b.EncodeToString(salt)+"."+b.EncodeToString(hash),nil
}
func verifyPassword(p,h string) bool{
 saltText,hashText,ok:=strings.Cut(h,".")
 if !ok || len(p)>256 {return false}
 b:=base64.RawStdEncoding
 salt,e1:=b.DecodeString(saltText)
 hash,e2:=b.DecodeString(hashText)
 return e1==nil && e2==nil && len(salt)==16 && len(hash)==32 && subtle.ConstantTimeCompare(hash,argon2.IDKey([]byte(p),salt,3,64*1024,2,32))==1
}
func (a *app) login(w http.ResponseWriter,r *http.Request){
 var input struct{Login,Password string}
 if err:=read(w,r,&input);err!=nil {fail(w,err);return}
 ctx:=r.Context()
 var id int64
 var h string
 err:=a.db.QueryRow(ctx,`SELECT id,password_hash FROM users WHERE login=$1`,strings.ToLower(strings.TrimSpace(input.Login))).Scan(&id,&h)
 if err!=nil && !errors.Is(err,pgx.ErrNoRows){fail(w,err);return}
 if !verifyPassword(input.Password,h){securityEvent("login_failed",input.Login,0,0);fail(w,problem{401,"Неверный логин или пароль"});return}
 token:=make([]byte,32)
 if _,err=rand.Read(token);err!=nil {fail(w,err);return}
 value:=base64.RawURLEncoding.EncodeToString(token)
 digest:=sha256.Sum256([]byte(value))
 tx,err:=a.db.Begin(ctx)
 if err!=nil {fail(w,err);return}
 defer tx.Rollback(ctx)
 _,err=tx.Exec(ctx,`DELETE FROM sessions WHERE expires_at<=now()`)
 if err==nil {_,err=tx.Exec(ctx,`INSERT INTO sessions VALUES($1,$2,now()+interval '8 hours')`,digest[:],id)}
 if err==nil {err=record(ctx,tx,0,id,"login",nil)}
 if err==nil {err=tx.Commit(ctx)}
 if err!=nil {fail(w,err);return}
 http.SetCookie(w,&http.Cookie{Name:"erp_session",Value:value,Path:"/",HttpOnly:true,Secure:a.secure,SameSite:http.SameSiteStrictMode,MaxAge:int((8*time.Hour).Seconds())})
 reply(w,map[string]bool{"ok":true})
}
func(a *app) logout(w http.ResponseWriter,r *http.Request){
 t,_:=r.Cookie("erp_session")
 digest:=sha256.Sum256([]byte(t.Value))
 if _,err:=a.db.Exec(r.Context(),`DELETE FROM sessions WHERE token_hash=$1`,digest[:]);err!=nil{fail(w,err);return}
 http.SetCookie(w,&http.Cookie{Name:"erp_session",Path:"/",HttpOnly:true,Secure:a.secure,SameSite:http.SameSiteStrictMode,MaxAge:-1})
 reply(w,map[string]bool{"ok":true})
}
func positive(s string) int64 {n,e:=strconv.ParseInt(s,10,64);if e!=nil||n<1{return 0};return n}
func company(r *http.Request) int64{return positive(r.URL.Query().Get("company"))}
func pathID(r *http.Request) int64{return positive(chi.URLParam(r,"id"))}
func(a *app) role(r *http.Request,c int64,admin bool) error {
 var role string
 err:=a.db.QueryRow(r.Context(),`SELECT role FROM user_companies WHERE company_id=$1 AND user_id=$2`,c,actor(r).ID).Scan(&role)
 if errors.Is(err,pgx.ErrNoRows) || (err==nil && admin && role!="admin"){return denied}
 return err
}
func record(ctx context.Context,tx pgx.Tx,c,u int64,action string,detail any)error{
 data,err:=json.Marshal(detail)
 if err!=nil{return err}
 _,err=tx.Exec(ctx,`INSERT INTO audit_logs(company_id,actor_id,action,detail) VALUES(nullif($1::bigint,0),$2,$3,$4)`,c,u,action,data)
 return err
}
func object(w http.ResponseWriter,r *http.Request,q queryer,sql string,args ...any){
 rows,err:=q.Query(r.Context(),sql,args...)
 if err!=nil {fail(w,err);return}
 defer rows.Close()
 data:=make([]map[string]any,0)
 fields:=rows.FieldDescriptions()
 for rows.Next(){
  values,err:=rows.Values()
  if err!=nil{fail(w,err);return}
  entry:=make(map[string]any,len(values))
  for i,v:=range values{entry[fields[i].Name]=v}
  data=append(data,entry)
 }
 if rows.Err()!=nil{fail(w,rows.Err());return}
 reply(w,data)
}
func (a *app) change(w http.ResponseWriter,r *http.Request,c int64,action string,fn func(pgx.Tx)(int64,error)){
 ctx:=r.Context()
 tx,err:=a.db.Begin(ctx)
 if err!=nil{fail(w,err);return}
 defer tx.Rollback(ctx)
 id,err:=fn(tx)
 if err==nil{err=record(ctx,tx,c,actor(r).ID,action,map[string]int64{"id":id})}
 if err==nil{err=tx.Commit(ctx)}
 if err!=nil{fail(w,err);return}
 reply(w,map[string]int64{"id":id})
}
func checkText(s string,max int) bool{return strings.TrimSpace(s)!="" && len([]rune(s))<=max}
func namedError(code,msg string) error{return conflict(fmt.Sprintf("%s: %s",code,msg))}

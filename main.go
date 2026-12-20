package main

import (
 "context"
 "database/sql"
 "embed"
 "log"
 "net/http"
 "os"
 "time"

 "github.com/go-chi/chi/v5"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgxpool"
 _ "github.com/jackc/pgx/v5/stdlib"
 "github.com/pressly/goose/v3"
)

//go:embed internal/migrations/*.sql
var migrations embed.FS

type app struct {
 db *pgxpool.Pool
 secure bool
}
func main() {
 ctx := context.Background()
 dsn := os.Getenv("DATABASE_URL")
 migrationDB, err := sql.Open("pgx", dsn)
 must(err)
 goose.SetBaseFS(migrations)
 must(goose.SetDialect("postgres"))
 must(goose.Up(migrationDB, "internal/migrations"))
 must(migrationDB.Close())
 db, err := pgxpool.New(ctx, dsn)
 must(err)
 defer db.Close()
 a := &app{db:db, secure: os.Getenv("ALLOW_HTTP") != "1"}
 must(a.bootstrap(ctx))
 r := chi.NewRouter()
 r.Route("/api",func(r chi.Router){
  r.Use(jsonRequests)
  r.Post("/login",a.login)
  r.Group(func(r chi.Router){
   r.Use(a.auth)
   r.Post("/logout",a.logout)
   r.Get("/me",a.me)
   r.Get("/catalog",a.catalog)
   r.Post("/companies",a.createCompany)
   r.Post("/catalog/{type}",a.createCatalog)
   r.Patch("/products/{id}",a.updateProduct)
   r.Get("/products/{id}/photo",a.productPhoto)
   r.Get("/users",a.users)
   r.Post("/users",a.createUser)
   r.Post("/memberships",a.membership)
   r.Get("/units",a.units)
   r.Get("/balances",a.balances)
   r.Get("/scan",a.scan)
   r.Get("/units/{id}",a.unit)
   r.Get("/units/{id}/history",a.history)
   r.Get("/documents",a.documents)
   r.Post("/documents/{kind}",a.postDocument)
   r.Get("/movement-history",a.movementHistory)
   r.Get("/movement-history/{id}/units",a.movementDetails)
   r.Get("/labels",a.labelJobs)
   r.Post("/labels",a.makeLabels)
   r.Get("/labels/shipments",a.labelShipments)
   r.Get("/labels/shipments/{id}",a.labelShipmentProducts)
   r.Get("/labels/history",a.labelPrintHistory)
   r.Post("/labels/preview",a.previewLabels)
   r.Post("/labels/printed",a.recordLabelPrint)
   r.Get("/labels/{id}/pdf",a.labelPDF)
   r.Post("/labels/{id}/confirm",a.confirmLabel)
   r.Get("/shipments",a.shipments)
   r.Post("/shipments",a.createShipment)
   r.Patch("/shipments/{id}/annex",a.updateShipmentAnnex)
   r.Patch("/shipments/{id}",a.payment)
   r.Get("/receiving/shipments",a.receivingShipments)
   r.Get("/receiving/initial-stock",a.initialStockDocuments)
   r.Get("/receiving/shipments/{id}",a.receivingDetail)
   r.Post("/receiving/shipments/{id}/plan",a.planShipmentUnits)
   r.Post("/receiving/shipments/{id}/scan",a.receiveShipmentUnit)
   r.Get("/import-archive",a.importArchiveSummary)
   r.Get("/import-archive/photos/{sku}",a.importArchivePhoto)
   r.Put("/import-archive/photos/{sku}",a.saveImportArchivePhoto)
   r.Get("/import-archive/{section}",a.importArchiveSection)
   r.Get("/audit",a.auditList)
  })
 })
 r.Handle("/*",http.FileServer(http.Dir("web/dist")))
 server := &http.Server{Addr:":8080",Handler:r,ReadHeaderTimeout:5*time.Second,ReadTimeout:20*time.Second,WriteTimeout:90*time.Second,MaxHeaderBytes:16384}
 log.Printf("ERP listening on %s",server.Addr)
 cert,key := os.Getenv("TLS_CERT"),os.Getenv("TLS_KEY")
 if cert!="" && key!="" { must(server.ListenAndServeTLS(cert,key)) } else { must(server.ListenAndServe()) }
}

func must(err error){if err!=nil {log.Fatal(err)}}

type queryer interface {
 Query(context.Context,string,...any)(pgx.Rows,error)
}

import { Fragment, useEffect, useRef, useState, type FormEvent, type MouseEvent, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { ArchiveCatalog, ArchiveLots, type ArchiveProduct, type ArchiveLot } from './import-archive';
import { adminScreens, importArchiveSections, defaultView, pageURL, pagesFor, readPageView, resolvePage, screens, writePageView, type ArchiveSection, type PageView } from './navigation';
import { photoJPEG } from './photo';
import './style.css';

type Named = {id:number; name:string};
type Company = Named & {role:'admin'|'warehouse'; test_mode:boolean; catalog_company_id:number; catalog_company_name:string};
type User = {login:string; system_admin:boolean; companies:Company[]};
type Product = Named & {sku:string; category_id:number|null};
type CatalogProduct = Product & {store_ids:number[]; catalog_number:number; description:string; ozon_url:string; has_photo:boolean};
type Catalog = {products:CatalogProduct[]; categories:Named[]; stores:Named[]; warehouses:(Named&{is_virtual:boolean})[]};
type Unit = Product & {code:string; serial:string|null; version:number; status:string; warehouse_id:number|null; warehouse:string|null};
type Row = Record<string, unknown>;
type Request = <T>(path:string, body?:object, method?:string, key?:string)=>Promise<T>;
type Context = {request:Request; catalog:Catalog; admin:boolean; company:number; testMode:boolean; refresh:()=>void};
const empty:Catalog = {products:[],categories:[],stores:[],warehouses:[]};
const paymentNames:Record<string,string> = {unpaid:'Не оплачено',planned:'Планируется оплата',paid:'Оплачено'};
const statuses:Record<string,string> = {available:'Доступен',written_off:'Списан',sold_ozon:'Продан через Ozon',unlocated:'Склад не указан',expected:'В пути'};
const operations:Record<string,string> = {receive:'Приёмка',move:'Перемещение',writeoff:'Списание',correct:'Корректировка',opening:'Импорт остатков',initial_stock:'Первичная приёмка',imported_move:'Импортированное перемещение'};
const errorText = (error:unknown) => error instanceof Error ? error.message : String(error);
const value = (form:FormData,key:string) => String(form.get(key) ?? '').trim();
const date = (x:unknown) => new Date(String(x)).toLocaleString('ru-RU');
const catalogNumber = (id:number) => String(id).padStart(3,'0');
const text = (x:unknown) => x == null ? '—' : typeof x === 'object' ? JSON.stringify(x) : String(x);
const newKey = () => Array.from(crypto.getRandomValues(new Uint8Array(24)), n => n.toString(16).padStart(2,'0')).join('');

async function api<T>(path:string, body?:object, method?:string, key?:string):Promise<T> {
  const response = await fetch('/api'+path, {
    method:method ?? (body ? 'POST' : 'GET'),
    headers:body ? {'Content-Type':'application/json', ...(key ? {'Idempotency-Key':key} : {})} : {},
    body:body ? JSON.stringify(body) : undefined
  });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error ?? 'Ошибка запроса');
  return result as T;
}

function useData<T>(load:()=>Promise<T>, dependencies:unknown[], emptyValue:T) {
  const [data,setData] = useState(emptyValue);
  const [error,setError] = useState('');
  const [loading,setLoading] = useState(true);
  const [revision,reload] = useState(0);
  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    load().then(result => {if(active) setData(result);})
      .catch(error => {if(active) {setData(emptyValue);setError(errorText(error));}})
      .finally(() => {if(active) setLoading(false);});
    return () => {active=false;};
  }, [...dependencies,revision]);
  return {data,error,loading,reload:()=>reload(v=>v+1)};
}

function Feedback({error,message}:{error?:string;message?:string}) {
  return <>{error && <p className="alert" role="alert">{error}</p>}{message && <p className="success" role="status">{message}</p>}</>;
}

function Form({children,onSubmit,label,reset=false,disabled=false,submitDisabled=false,inline=false,secondary=false,cancel}:{
  children?:ReactNode; onSubmit:(form:FormData)=>Promise<void>; label:string; reset?:boolean; disabled?:boolean;
  submitDisabled?:boolean; inline?:boolean; secondary?:boolean; cancel?:{label:string; onClick:()=>void};
}) {
  const [error,setError] = useState('');
  const [busy,setBusy] = useState(false);
  async function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const element = event.currentTarget;
    setBusy(true);setError('');
    try {await onSubmit(new FormData(element));if(reset) element.reset();}
    catch(error) {setError(errorText(error));}
    finally {setBusy(false);}
  }
  return <form onSubmit={submit}>
    <fieldset disabled={busy || disabled}>
      <div className={inline?'form-layout form-inline':'form-layout'}>
        {children&&<div className="form-grid">{children}</div>}
        <div className="actions">
          <button type="submit" disabled={submitDisabled} className={secondary?'secondary':undefined} aria-busy={busy}
            aria-label={busy?'Выполняется…':undefined}>
            <span className="button-label">{label}</span>
          </button>
          {cancel&&<button type="button" className="secondary" onClick={cancel.onClick}>{cancel.label}</button>}
        </div>
      </div>
    </fieldset>
    <Feedback error={error}/>
  </form>;
}
function Select({name,items,label,optional=false,emptyLabel='Выберите',defaultValue=''}:{
  name:string;items:Named[];label:string;optional?:boolean;emptyLabel?:string;defaultValue?:string|number;
}) {
  return <label>{label}<select name={name} defaultValue={defaultValue} required={!optional}>
    <option value="">{emptyLabel}</option>{items.map(i=><option key={i.id} value={i.id}>{i.name}</option>)}
  </select></label>;
}
function Table({headers,rows,emptyMessage='Записей пока нет'}:{headers:string[];rows:ReactNode[][];emptyMessage?:string}) {
  if (!rows.length) return <p className="empty">{emptyMessage}</p>;
  return <div className="table-scroll"><table><thead><tr>{headers.map(h=><th key={h}>{h}</th>)}</tr></thead>
    <tbody>{rows.map((row,i)=><tr key={i}>{row.map((cell,j)=><td key={j}>{cell}</td>)}</tr>)}</tbody>
  </table></div>;
}
function Panel({title,children}:{title:string;children:ReactNode}) {
  return <section className="panel"><h2>{title}</h2>{children}</section>;
}
type LinkTo = (change:Partial<PageView>)=>{href:string;onClick:(event:MouseEvent<HTMLAnchorElement>)=>void};

function App() {
  const session=useData(()=>api<User[]>('/me'),[],[]);
  const user=session.data[0];
  const [view,setView]=useState(readPageView);
  const [error,setError]=useState('');
  function membership(id:number) {
    return user?.companies.find(company=>company.id===id)??user?.companies[0];
  }
  function access(id:number) {
    const member=membership(id);
    const catalogAdmin=user?.companies.some(c=>c.id===member?.catalog_company_id&&c.role==='admin')??false;
    return {company:member?.id??0,admin:member?.role==='admin',catalogAdmin,system:user?.system_admin??false};
  }
  const company=membership(view.company);
  const permissions=access(view.company);
  const page=resolvePage(view,permissions);
  const {company:companyID,screen:active,tab,shipment,unit}=page;
  const {admin}=permissions;
  const subpages=pagesFor(active,permissions);

  useEffect(()=>{
    const restore=()=>setView(readPageView());
    window.addEventListener('popstate',restore);
    return ()=>window.removeEventListener('popstate',restore);
  },[]);
  useEffect(()=>{
    if(user) writePageView(page,true);
  },[user,companyID,active,tab,shipment,unit]);

  function target(change:Partial<PageView>) {
    const next={...page,...change};
    if(next.company!==companyID||next.screen!==active) {
      next.tab=change.tab??'';
      next.shipment=change.shipment??0;
      next.unit=change.unit??0;
    }
    return resolvePage(next,access(next.company));
  }
  function navigate(change:Partial<PageView>,replace=false) {
    const next=target(change);
    if(pageURL(next).href!==window.location.href) window.scrollTo(0,0);
    writePageView(next,replace);
    setView(next);
  }
  const link:LinkTo=change=>({
    href:pageURL(target(change)).href,
    onClick:event=>{
      if(event.button!==0||event.metaKey||event.ctrlKey||event.shiftKey||event.altKey) return;
      event.preventDefault();
      navigate(change);
    },
  });
  function selectShipment(id:number) {
    const current=readPageView();
    if(current.company===companyID&&current.screen===active&&current.tab===tab) navigate({shipment:id});
  }
  const catalogResult=useData(async()=>{
    if(!companyID) return {company:0,data:empty};
    const [data]=await api<Catalog[]>('/catalog?company='+companyID);
    return {company:companyID,data:data??empty};
  },[companyID,user?.login],{company:0,data:empty});
  const catalog=catalogResult.data.company===companyID?catalogResult.data.data:empty;
  const request:Request=(path,body,method,key)=>api(path+(path.includes('?')?'&':'?')+'company='+companyID,body,method,key);
  const context:Context={request,catalog,admin,company:companyID,testMode:company?.test_mode??false,refresh:catalogResult.reload};
  if(session.loading&&!user) return <main className="login"><p>Загрузка…</p></main>;
  if(!user) return <main className="login"><div className="mark">С</div><h1>Складская ERP</h1>
    <Form label="Войти" onSubmit={async f=>{await api('/login',{Login:value(f,'login'),Password:String(f.get('password'))});session.reload();}}>
      <label>Логин<input name="login" autoComplete="username" required autoFocus/></label>
      <label>Пароль<input name="password" type="password" autoComplete="current-password" required/></label>
    </Form>
  </main>;
  const legalEntities=Array.from(new Map(user.companies.map(c=>[c.catalog_company_id,c.catalog_company_name])));
  const accountingCompanies=user.companies.filter(c=>c.catalog_company_id===company?.catalog_company_id);
  function show() {
    switch(active){
      case 'Остатки':return <Balances {...context}/>;
      case 'Товары':return <Products {...context} admin={permissions.catalogAdmin} tab={tab} link={link}/>;
      case 'Экземпляры':return <Units {...context} tab={tab} unit={unit} link={link}
        openUnit={id=>{
          const current=readPageView();
          if(current.company===companyID&&current.screen===active&&current.tab===tab) navigate({unit:id});
        }}/>;
      case 'Приёмка':return tab==='initial'?<InitialReceiving {...context} link={link}/>:
        <Receive {...context} shipment={shipment} selectShipment={selectShipment}
          openShipment={id=>navigate({screen:'Поставки',tab:'register',shipment:id})}/>;
      case 'Перемещение':return <Move {...context} kind="move" history={tab==='history'} link={link}/>;
      case 'Списание':return <Move {...context} kind="writeoff" link={link}/>;
      case 'Этикетки':return tab==='history'?<LabelHistory {...context}/>:<LabelPreparation {...context}
        shipment={shipment} selectShipment={selectShipment} onHistory={()=>navigate({tab:'history'})}/>;
      case 'Поставки':return <Shipments {...context} tab={tab} shipment={shipment} selectShipment={selectShipment} link={link}
        onCreated={id=>{
          const current=readPageView();
          if(current.company===companyID&&current.screen===active&&current.tab==='create') {
            navigate({tab:'register',shipment:id},true);
          }
        }}/>;
      case 'Архив импорта':return <ImportArchive {...context} section={importArchiveSections.find(item=>item.id===tab)?.id??'catalog'}/>;
      case 'Настройки':return <Settings {...context} tab={tab} user={user} reloadUser={session.reload}/>;
    }
  }
  return <div className="layout">
    <aside><div className="brand"><div className="mark">С</div><strong>Складская ERP</strong></div>
      <nav className="main-nav" aria-label="Разделы">{screens.filter(s=>company ? !adminScreens.includes(s)||admin : s==='Настройки').map(s=>
        <a key={s} className="button" aria-current={s===active?'location':undefined}
          {...link({screen:s,tab:'',shipment:0,unit:0})}>{s}</a>)}</nav>
      <div className="account"><strong>{user.login}</strong><button className="secondary" onClick={async()=>{try{
        await api('/logout',{});writePageView(defaultView,true);setView(defaultView);session.reload();
      }catch(e){setError(errorText(e));}}}>Выйти</button></div>
    </aside>
    <main>
      <header><h1>{active}</h1>{company&&<div className="company-controls">
        <label>Юрлицо<select value={company.catalog_company_id} onChange={e=>{
          const owner=Number(e.target.value);
          const next=user.companies.find(c=>c.id===owner)??user.companies.find(c=>c.catalog_company_id===owner);
          if(next) navigate({company:next.id});
        }}>
          {legalEntities.map(([id,name])=><option key={id} value={id}>{name}</option>)}
        </select></label>
        {(accountingCompanies.length>1||company.test_mode)&&<label>Учёт<select value={company.id} onChange={e=>navigate({company:Number(e.target.value)})}>
          {accountingCompanies.map(c=><option key={c.id} value={c.id}>{c.test_mode?'Тестовый':'Рабочий'}</option>)}
        </select></label>}
      </div>}</header>
      {subpages.length>1&&<nav className="section-nav" aria-label={'Страницы раздела «'+active+'»'}>
        {subpages.map(item=><a key={item.id} className="button secondary" aria-current={item.id===tab?'page':undefined}
          {...link({tab:item.id,unit:0,...(active==='Поставки'?{shipment:0}:{})})}>{item.label}</a>)}
      </nav>}
      <Feedback error={error||catalogResult.error}/><div key={active+':'+companyID} className="content">{show()}</div>
    </main>
  </div>;
}

function Balances({request,catalog}:Context) {
  const data=useData(()=>request<Row[]>('/balances'),[],[]);
  return <><Feedback error={data.error}/><div className="metrics">{catalog.warehouses.map(w=><article key={w.id} className="panel">
    <div>{w.name}</div><strong>{data.data.filter(r=>r.warehouse===w.name).reduce((sum,r)=>sum+Number(r.available),0)}</strong><small>Доступно, шт.</small>
  </article>)}</div><Panel title="Остатки по складам">
    <Table headers={['Склад','Артикул','Товар','Доступно, шт.']} rows={data.data.map(r=>[text(r.warehouse),text(r.sku),text(r.name),text(r.available)])}/>
  </Panel></>;
}
function StoreOptions({stores,selected=[]}:{stores:Named[];selected?:number[]}) {
  if(!stores.length) return null;
  return <fieldset className="store-options">
    <legend>Магазины</legend>
    <div>{stores.map(store=><label key={store.id}>
      <input type="checkbox" name="stores" value={store.id} defaultChecked={selected.includes(store.id)}/>
      {store.name}
    </label>)}</div>
  </fieldset>;
}

const productPhotoURL = (id:number,company:number,version:number) => '/api/products/'+id+'/photo?company='+company+'&v='+version;

function ProductForm({catalog,product,existingPhoto,onSave,onCancel}:{
  catalog:Catalog; product?:CatalogProduct; existingPhoto?:string;
  onSave:(form:FormData,photo?:string)=>Promise<void>; onCancel?:()=>void;
}) {
  const [photo,setPhoto]=useState<string>();
  const [processing,setProcessing]=useState(false);
  const [error,setError]=useState('');
  const fileInput=useRef<HTMLInputElement>(null);
  const preview=photo===undefined?existingPhoto:photo?'data:image/jpeg;base64,'+photo:undefined;

  async function loadPhoto(getFile:()=>Promise<File>) {
    if(processing) return;
    setProcessing(true);
    setError('');
    try {setPhoto(await photoJPEG(await getFile()));}
    catch(error) {setError(errorText(error));}
    finally {setProcessing(false);}
  }

  async function readClipboard() {
    let items:ClipboardItems;
    try {items=await navigator.clipboard.read();}
    catch {throw new Error('Выделите область фото и нажмите ⌘V или Ctrl+V');}
    for (const item of items) {
      const type=item.types.find(type=>type.startsWith('image/'));
      if(type) return new File([await item.getType(type)],'clipboard-image',{type});
    }
    throw new Error('Скопируйте изображение и вставьте его сюда');
  }

  return <Form label={product?'Сохранить':'Добавить товар'} reset={!product} submitDisabled={processing}
    cancel={onCancel?{label:'Отмена',onClick:onCancel}:undefined}
    onSubmit={async form=>{
      await onSave(form,photo);
      setPhoto(undefined);
      setError('');
    }}>
    <label>Название<input name="name" required maxLength={120} defaultValue={product?.name}/></label>
    {!product&&<label>Артикул<input name="sku" required maxLength={28}/></label>}
    <label className="wide">Описание<textarea name="description" rows={4} maxLength={10000} defaultValue={product?.description}/></label>
    <div className="product-photo-field wide" role="group" aria-label="Фото товара" tabIndex={0} onPaste={event=>{
      if(event.currentTarget.closest('fieldset:disabled')) return;
      const file=Array.from(event.clipboardData.files).find(file=>file.type.startsWith('image/'))??
        Array.from(event.clipboardData.items).find(item=>item.kind==='file'&&item.type.startsWith('image/'))?.getAsFile();
      event.preventDefault();
      if(file) void loadPhoto(async()=>file);
      else setError('Скопируйте изображение и вставьте его сюда');
    }}>
      {preview&&<img className="product-photo-preview" src={preview} alt="Фото товара"/>}
      <div>
        <div className="actions">
          <button type="button" className="secondary" disabled={processing} onClick={()=>loadPhoto(readClipboard)}>
            Вставить фото из буфера
          </button>
          <button type="button" className="secondary" disabled={processing} onClick={()=>fileInput.current?.click()}>Выбрать файл</button>
          <input ref={fileInput} type="file" accept="image/*" hidden onChange={event=>{
            const file=event.currentTarget.files?.[0];
            event.currentTarget.value='';
            if(file) void loadPhoto(async()=>file);
          }}/>
          {preview&&<button type="button" className="secondary" disabled={processing} onClick={()=>{setPhoto('');setError('');}}>Удалить фото</button>}
        </div>
        {processing?<small role="status">Обрабатываем фото…</small>:<small>Также можно нажать ⌘V или Ctrl+V в этой области.</small>}
        <Feedback error={error}/>
      </div>
    </div>
    <label className="wide">Ссылка на Ozon<input name="ozon" type="url" maxLength={2048} defaultValue={product?.ozon_url}
      placeholder="https://www.ozon.ru/product/…"/></label>
    {(catalog.categories.length>0||catalog.stores.length>0)&&<details className="product-form-settings wide">
      <summary>Категория и магазины</summary>
      <div className="form-grid">
        {catalog.categories.length>0&&<Select name="category" label="Категория" items={catalog.categories}
          optional emptyLabel="Без категории" defaultValue={product?.category_id??''}/>}
        <StoreOptions stores={catalog.stores} selected={product?.store_ids}/>
      </div>
    </details>}
  </Form>;
}

function Products({catalog,request,admin,company,refresh,tab,link}:Context&{tab:string;link:LinkTo}) {
  const [filter,setFilter]=useState('');
  const [category,setCategory]=useState(0);
  const [store,setStore]=useState(0);
  const [selected,setSelected]=useState<CatalogProduct>();
  const [openProduct,setOpenProduct]=useState(0);
  const [addedProduct,setAddedProduct]=useState(0);
  const [photoVersion,setPhotoVersion]=useState(0);
  const visibleProduct=catalog.products.find(item=>item.id===openProduct);
  if(tab==='create'&&admin) return <Panel title="Новый товар">
    <ProductForm catalog={catalog} onSave={async (form,photo)=>{
      const saved=await request<{id:number}>('/catalog/products',{
        Name:value(form,'name'),SKU:value(form,'sku'),Description:value(form,'description'),OzonURL:value(form,'ozon'),Photo:photo,
        CategoryID:Number(value(form,'category')),StoreIDs:form.getAll('stores').map(Number),
      });
      refresh();
      setOpenProduct(saved.id);
      setAddedProduct(saved.id);
    }}/>
    {addedProduct>0&&<p className="success" role="status">Товар добавлен. <a {...link({tab:'catalog'})}>Открыть карточку</a></p>}
  </Panel>;
  if(tab==='categories'&&admin) return <>
    <Panel title="Категории товаров">
      <Table headers={['Название']} rows={catalog.categories.map(category=>[category.name])}/>
    </Panel>
    <Panel title="Новая категория">
      <Form label="Добавить категорию" reset onSubmit={async f=>{
        await request('/catalog/categories',{Name:value(f,'name')});refresh();
      }}><label>Название<input name="name" required maxLength={120}/></label></Form>
    </Panel>
  </>;
  if(tab==='stores') return <>
    <Panel title="Магазины юрлица">
      <Table headers={['Название','Товаров в ассортименте']} emptyMessage="У этого юрлица пока нет магазинов"
        rows={catalog.stores.map(item=>[item.name,catalog.products.filter(p=>p.store_ids.includes(item.id)).length])}/>
    </Panel>
    {admin&&<Panel title="Новый магазин">
      <Form label="Добавить магазин" reset onSubmit={async f=>{
        await request('/catalog/stores',{Name:value(f,'name')});refresh();
      }}><label>Название<input name="name" required maxLength={120}/></label></Form>
    </Panel>}
  </>;
  const activeCategory=catalog.categories.some(item=>item.id===category)?category:0;
  const query=filter.trim().toLowerCase();
  const products=catalog.products.filter(p=>
    (!activeCategory||p.category_id===activeCategory)&&
    (store===0||(store===-1?p.store_ids.length===0:p.store_ids.includes(store)))&&
    (p.name+' '+p.sku+' '+catalogNumber(p.catalog_number)).toLowerCase().includes(query));
  return <>
    {selected&&admin?<Panel title={'Редактирование товара '+selected.sku}><ProductForm key={selected.id} catalog={catalog}
      product={selected} existingPhoto={selected.has_photo?productPhotoURL(selected.id,company,photoVersion):undefined}
      onCancel={()=>setSelected(undefined)} onSave={async (form,photo)=>{
        const name=value(form,'name');
        const categoryID=Number(value(form,'category'))||null;
        const storeIDs=form.getAll('stores').map(Number);
        const description=value(form,'description');
        const ozonURL=value(form,'ozon');
        const storesChanged=storeIDs.length!==selected.store_ids.length||storeIDs.some(id=>!selected.store_ids.includes(id));
        const changes={
          ...(name!==selected.name?{Name:name}:{}),
          ...(categoryID!==selected.category_id?{CategoryID:categoryID??0}:{}),
          ...(storesChanged?{StoreIDs:storeIDs}:{}),
          ...(description!==selected.description?{Description:description}:{}),
          ...(ozonURL!==selected.ozon_url?{OzonURL:ozonURL}:{}),
          ...(photo!==undefined?{Photo:photo}:{}),
        };
        if(Object.keys(changes).length) {
          await request('/products/'+selected.id,changes,'PATCH');
          if(photo!==undefined) setPhotoVersion(version=>version+1);
          refresh();
        }
        setSelected(undefined);
      }}/></Panel>:visibleProduct&&<Panel title={visibleProduct.name}>
      <div className="catalog-product-details">
        {visibleProduct.has_photo&&<img className="product-photo-preview" src={productPhotoURL(visibleProduct.id,company,photoVersion)}
          alt={visibleProduct.name}/>}
        <div>
          <p>Артикул {visibleProduct.sku}</p>
          {visibleProduct.description&&<p className="product-description">{visibleProduct.description}</p>}
          <div className="actions">
            {visibleProduct.ozon_url&&<a className="button secondary" href={visibleProduct.ozon_url} target="_blank" rel="noopener noreferrer">Открыть на Ozon</a>}
            <button type="button" className="secondary" onClick={()=>setOpenProduct(0)}>Закрыть карточку</button>
          </div>
        </div>
      </div>
    </Panel>}
    <Panel title="Каталог товаров">
      <div className="form-grid">
        <label>Поиск<input value={filter} onChange={e=>setFilter(e.target.value)} placeholder="Название, артикул или № товара"/></label>
        <label>Категория<select value={activeCategory} onChange={e=>setCategory(Number(e.target.value))}>
          <option value={0}>Все категории</option>
          {catalog.categories.map(item=><option key={item.id} value={item.id}>{item.name}</option>)}
        </select></label>
        {catalog.stores.length>0&&<label>Магазин<select value={store} onChange={e=>setStore(Number(e.target.value))}>
          <option value={0}>Все товары юрлица</option>
          <option value={-1}>Без магазина</option>
          {catalog.stores.map(item=><option key={item.id} value={item.id}>{item.name}</option>)}
        </select></label>}
      </div>
      <Table headers={['№ товара','Артикул','Название','Категория','Магазины',...(admin?['Действие']:[])]}
        emptyMessage={query||activeCategory||store?'Товары не найдены':'В каталоге пока нет товаров'}
        rows={products.map(p=>[catalogNumber(p.catalog_number),p.sku,
          <button type="button" className="product-name" onClick={()=>{
            setSelected(undefined);
            setOpenProduct(p.id);
            window.scrollTo(0,0);
          }}>{p.name}</button>,
          catalog.categories.find(c=>c.id===p.category_id)?.name??'—',
          catalog.stores.filter(s=>p.store_ids.includes(s.id)).map(s=>s.name).join(', ')||'—',
          ...(admin?[<button type="button" className="secondary" aria-label={'Изменить товар '+p.sku} onClick={()=>{
            setSelected(p);
            window.scrollTo(0,0);
          }}>Изменить</button>]:[])])}/>
    </Panel>
  </>;
}

async function scanUnit(request:Request,code:string) {
  const [result]=await request<(Unit|Product)[]>('/scan?code='+encodeURIComponent(code));
  if(!result) throw new Error('Запись не найдена');
  if(!('code' in result)) throw new Error('Введите QR-код экземпляра');
  return result;
}
function Scanner({onCode,individual=false,disabled=false}:{onCode:(code:string)=>Promise<void>;individual?:boolean;disabled?:boolean}) {
  return <Form label={individual?'Добавить экземпляр':'Найти по коду'} disabled={disabled} reset inline onSubmit={f=>onCode(value(f,'code'))}>
    <label>QR-код экземпляра
      <input name="code" placeholder="Сканируйте код или введите вручную" required autoFocus autoComplete="off" maxLength={100}/>
    </label>
  </Form>;
}
function Units({request,tab,unit,link,openUnit,...ctx}:Context&{
  tab:string;unit:number;link:LinkTo;openUnit:(id:number)=>void;
}) {
  const [query,setQuery]=useState('');
  const [status,setStatus]=useState('');
  const [warehouse,setWarehouse]=useState('');
  const [page,setPage]=useState(0);
  const registry=tab==='register'&&unit===0;
  const list=useData(()=>registry?request<Unit[]>('/units?'+new URLSearchParams({q:query,status,warehouse,offset:String(page*100)})):
    Promise.resolve([]),[registry,query,status,warehouse,page],[]);
  const rows=(units:Unit[])=>units.map(u=>[
    <a className="mono" {...link({unit:u.id})}>{u.code}</a>,u.sku,u.name,u.serial??'—',u.warehouse??'—',statuses[u.status],
  ]);
  const headers=['Код','Артикул','Товар','Серийный номер','Склад','Статус'];
  if(unit>0) return <UnitDetails key={unit} id={unit} request={request} company={ctx.company} testMode={ctx.testMode}
    back={<a className="back-link" {...link({unit:0})}>← {tab==='scan'?'К поиску':'К реестру'}</a>}/>;
  if(tab==='scan') return <Panel title="Поиск по QR-коду">
    <Scanner onCode={async code=>openUnit((await scanUnit(request,code)).id)}/>
  </Panel>;
  return <Panel title="Реестр экземпляров">
    <div className="form-grid">
      <label>Поиск<input value={query} onChange={e=>{setQuery(e.target.value);setPage(0);}} placeholder="Код, товар или серийный номер"/></label>
      <label>Склад<select value={warehouse} onChange={e=>{setWarehouse(e.target.value);setPage(0);}}><option value="">Все</option>{ctx.catalog.warehouses.map(w=><option key={w.id} value={w.id}>{w.name}</option>)}</select></label>
      <label>Статус<select value={status} onChange={e=>{setStatus(e.target.value);setPage(0);}}><option value="">Все</option>{Object.entries(statuses).map(([v,n])=><option key={v} value={v}>{n}</option>)}</select></label>
    </div>
    <Feedback error={list.error}/>{list.loading?<p role="status">Загружаем экземпляры…</p>:
      <Table headers={headers} rows={rows(list.data)}/>}
    {(page>0||list.data.length===100)&&<div className="actions">
      <button className="secondary" disabled={page===0||list.loading} onClick={()=>setPage(v=>v-1)}>Назад</button>
      <button className="secondary" disabled={list.data.length<100||list.loading} onClick={()=>setPage(v=>v+1)}>Далее</button>
    </div>}
  </Panel>;
}

function UnitDetails({id,request,company,testMode,back}:{
  id:number;request:Request;company:number;testMode:boolean;back:ReactNode;
}) {
  const detail=useData(async()=>{
    const [unit]=await request<Unit[]>('/units/'+id);
    if(!unit) throw new Error('Экземпляр не найден');
    return unit;
  },[id],undefined);
  return <>{back}<Feedback error={detail.error}/>
    {detail.loading?<p role="status">Загружаем экземпляр…</p>:detail.data&&
      <UnitCard unit={detail.data} request={request} company={company} testMode={testMode}/>}
  </>;
}
function UnitCard({unit,request,company,testMode}:{unit:Unit;request:Request;company:number;testMode:boolean}) {
  const history=useData(()=>request<Row[]>('/units/'+unit.id+'/history'),[unit.id],[]);
  return <Panel title={unit.code+' · '+unit.name}>
    <p>{[unit.sku,unit.warehouse,statuses[unit.status]].filter(Boolean).join(' · ')}</p>
    {unit.status==='expected'&&<p>У перевозчика, ожидает приёмки.</p>}
    {unit.serial&&<p>Серийный номер {unit.serial}</p>}
    <details className="unit-label-print"><summary>Печать этикетки</summary>
      <UnitLabel unit={unit} request={request} company={company} testMode={testMode}/>
    </details>
    <h3>История движений</h3><Feedback error={history.error}/>
    <Table headers={['Когда','Операция','Откуда','Куда','Статус после','Основание','Автор']}
      emptyMessage={unit.status==='expected'?'Движения появятся после приёмки':'Движений пока нет'}
      rows={history.data.map(r=>[date(r.created_at),operations[text(r.kind)],
        r.before_status==='expected'?statuses.expected:text(r.source),
        r.after_status==='expected'?statuses.expected:text(r.destination),
        statuses[text(r.after_status)],text(r.reason),text(r.login)])}/>
  </Panel>;
}
function useOperation<T>(request:Request,path:string,storageKey:string) {
  return async (body:object) => {
    const payload=JSON.stringify(body);
    let pending:{payload:string;key:string}|null=null;
    try{pending=JSON.parse(sessionStorage.getItem(storageKey)??'null');}catch{/* start a new key */}
    const key=pending?.payload===payload?pending.key:newKey();
    sessionStorage.setItem(storageKey,JSON.stringify({payload,key}));
    const result=await request<T>(path,body,'POST',key);
    sessionStorage.removeItem(storageKey);
    return result;
  };
}
function useDocument(request:Request,kind:string,company:number) {
  return useOperation<{id:number}>(request,'/documents/'+kind,'erp-document:'+company+':'+kind);
}

type ReceiptUnit = {id:number; code:string; sku:string; name:string; received_at?:string};
type ReceiptCounts = {expected_count:number; received_count:number};
type ReceiptShipment = ReceiptCounts & {
  id:number; reference:string; annex_number:string|null; shipment_date:string|null;
  archived:boolean; scannable:boolean;
};
type ReceiptDetail = ReceiptCounts & {
  reference:string; warehouse:string; expected:ReceiptUnit[]; received:ReceiptUnit[];
};
const receiptPageSize = 50;

function useReceipt(request:Request,shipment:number,expectedPage:number,receivedPage:number) {
  return useData(async()=>{
    const params=new URLSearchParams({
      expected_offset:String(expectedPage*receiptPageSize),
      received_offset:String(receivedPage*receiptPageSize),
    });
    const [detail]=await request<ReceiptDetail[]>('/receiving/shipments/'+shipment+'?'+params);
    if(!detail) throw new Error('Поставка не найдена');
    return detail;
  },[shipment,expectedPage,receivedPage],undefined);
}

function ReceiptList({title,units,count,page,setPage,children}:{
  title:string; units:ReceiptUnit[]; count:number; page:number; setPage:(page:number)=>void; children?:ReactNode;
}) {
  const received=units.some(unit=>unit.received_at);
  return <Panel title={title+' · '+count.toLocaleString('ru-RU')}>
    <Table headers={['QR-код','Артикул','Товар',...(received?['Время приёмки']:[])]}
      rows={units.map(unit=>[
        <span className="mono receipt-code">{unit.code}</span>,unit.sku,unit.name,
        ...(received?[unit.received_at?date(unit.received_at):'—']:[]),
      ])}/>
    {count>receiptPageSize&&<div className="actions">
      <button type="button" className="secondary" disabled={page===0} onClick={()=>setPage(page-1)}>Назад</button>
      <span>{page*receiptPageSize+1}–{Math.min((page+1)*receiptPageSize,count)} из {count}</span>
      <button type="button" className="secondary" disabled={(page+1)*receiptPageSize>=count} onClick={()=>setPage(page+1)}>Далее</button>
    </div>}
    {children}
  </Panel>;
}

function Receive({request,admin,openShipment,shipment,selectShipment}:Context&{
  openShipment:(id:number)=>void; shipment:number; selectShipment:(id:number)=>void;
}) {
  const shipments=useData(()=>request<ReceiptShipment[]>('/receiving/shipments'),[],[]);
  const [scanning,setScanning]=useState(0);
  const [search,setSearch]=useState('');
  const selected=shipments.data.find(item=>item.id===shipment);
  const query=search.trim().toLowerCase();
  const matches=shipments.data.filter(item=>
    [item.id,item.reference,item.annex_number].some(value=>String(value??'').toLowerCase().includes(query)));
  const options=selected&&!matches.some(item=>item.id===selected.id)?[selected,...matches]:matches;
  return <>
    <Panel title="Приёмка поставок">
      <Feedback error={shipments.error}/>
      {shipments.data.length>0?<div className="form-grid">
        <label>Поиск поставки<input value={search} onChange={e=>setSearch(e.target.value)} placeholder="Номер, приложение или название"/></label>
        <label>Поставка<select value={selected?.id??''} disabled={scanning>0} onChange={e=>selectShipment(Number(e.target.value))}>
          <option value="">{matches.length?'Выберите поставку':'По этому запросу ничего не найдено'}</option>
          {options.map(item=><option key={item.id} value={item.id}>
            {item.reference} · № {item.id}{item.annex_number&&item.annex_number!==item.reference?' · '+item.annex_number:''}
            {' · '}{item.archived?'архив импорта':item.expected_count?'в пути '+numberText(item.expected_count)+' шт.':
              item.received_count?'принята':'без состава'}
          </option>)}
        </select></label>
      </div>:!shipments.loading&&!shipments.error&&<>
        <p>Поставок пока нет.</p>
        {admin&&<button type="button" className="secondary" onClick={()=>openShipment(0)}>Открыть поставки</button>}
      </>}
    </Panel>
    {selected&&<ShipmentReceipt key={selected.id} entry={selected} request={request}
      openShipment={admin?()=>openShipment(selected.id):undefined}
      onProgress={setScanning} onAccepted={shipments.reload}/>}
  </>;
}

function ShipmentReceipt({entry,request,openShipment,onProgress,onAccepted}:{
  entry:ReceiptShipment; request:Request; openShipment?:()=>void;
  onProgress:(count:number)=>void; onAccepted:()=>void;
}) {
  const shipment=entry.id;
  const [expectedPage,setExpectedPage]=useState(0);
  const [receivedPage,setReceivedPage]=useState(0);
  const [pending,setPending]=useState(0);
  const [message,setMessage]=useState('');
  const [error,setError]=useState('');
  const queue=useRef(Promise.resolve());
  const queueSize=useRef(0);
  const inputRef=useRef<HTMLInputElement>(null);
  const receipt=useReceipt(request,shipment,expectedPage,receivedPage);
  const detail=receipt.data;

  function showPending() {
    setPending(queueSize.current);
    onProgress(queueSize.current);
  }
  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const input=inputRef.current;
    const code=input?.value.trim();
    if(!input||!code) return;
    input.value='';
    input.focus();
    queueSize.current+=1;
    showPending();
    queue.current=queue.current.then(async()=>{
      try {
        const result=await request<{code:string; already_received:boolean}>('/receiving/shipments/'+shipment+'/scan',{Code:code});
        setError('');
        setMessage(result.code+(result.already_received?' уже принят':' принят на склад'));
        setExpectedPage(0);
        setReceivedPage(0);
        receipt.reload();
        onAccepted();
      } catch(error) {
        setMessage('');
        setError(code+' · '+errorText(error));
      } finally {
        queueSize.current-=1;
        showPending();
      }
    });
  }

  return <>
    <Feedback error={receipt.error}/>
    {detail&&<>
      {entry.scannable&&<Panel title={detail.warehouse}>
        <form className="form-layout form-inline" onSubmit={submit}>
          <label className="search">QR-код экземпляра<input ref={inputRef} required autoFocus
            autoComplete="off" spellCheck={false} placeholder="Отсканируйте QR-код"/></label>
          <div className="actions"><button type="submit">Принять</button></div>
        </form>
        {pending>0&&<small>Сканов в обработке · {pending}</small>}
        <Feedback error={error} message={message}/>
      </Panel>}
      {!entry.scannable&&!entry.archived&&detail.received_count===0?<Panel title="Состав поставки">
        <p>Товары ещё не добавлены. После оформления состава здесь появятся QR-коды для приёмки.</p>
        {openShipment&&<button type="button" className="secondary" onClick={openShipment}>Добавить состав</button>}
      </Panel>:<div className="columns receipt-lists">
        {entry.scannable&&<ReceiptList title="В пути" units={detail.expected} count={detail.expected_count} page={expectedPage} setPage={setExpectedPage}/>}
        <ReceiptList title={entry.archived?'Учтено при импорте':'Принято на склад'} units={detail.received} count={detail.received_count} page={receivedPage} setPage={setReceivedPage}>
          {openShipment&&<div className="actions"><button type="button" className="secondary" onClick={openShipment}>Открыть карточку поставки</button></div>}
        </ReceiptList>
      </div>}
    </>}
  </>;
}
type InitialStockDocument = {id:number; created_at:string; reason:string; warehouse:string; quantity:number; reversed:boolean};
const initialStockPageSize = 25;
const initialStockLimit = 50000;

function readInitialStockQuantities(text:string,products:Product[]) {
  const known=new Map(products.map(item=>[item.sku.toUpperCase(),item.id]));
  const quantities:Record<number,string>={};
  for(const [index,row] of text.split(/\r?\n/).filter(row=>row.trim()!=='').entries()) {
    const [sku,quantity,...extra]=row.split('\t').map(cell=>cell.trim());
    if(index===0&&sku.toLowerCase()==='артикул'&&quantity?.toLowerCase()==='количество') continue;
    const product=known.get(sku.toUpperCase());
    if(product===undefined) throw new Error('В строке '+(index+1)+' неизвестный артикул «'+sku+'»');
    const count=Number(quantity);
    if(extra.length||!/^\d+$/.test(quantity??'')||count>initialStockLimit) {
      throw new Error('В строке '+(index+1)+' нужны артикул и количество от 0 до 50 000');
    }
    if(quantities[product]!==undefined) throw new Error('Артикул '+sku+' указан дважды');
    quantities[product]=count===0?'':String(count);
  }
  if(!Object.keys(quantities).length) throw new Error('Вставьте строки с артикулами и количеством');
  return quantities;
}

function InitialReceiving({request,catalog,company,testMode,link}:Context&{link:LinkTo}) {
  const warehouses=catalog.warehouses.filter(item=>!item.is_virtual);
  const [warehouseID,setWarehouseID]=useState(0);
  const [search,setSearch]=useState('');
  const [quantities,setQuantities]=useState<Record<number,string>>({});
  const [message,setMessage]=useState('');
  const [posting,setPosting]=useState(false);
  const [page,setPage]=useState(0);
  const [printID,setPrintID]=useState(0);
  const warehouse=warehouses.find(item=>item.id===warehouseID)??(warehouses.length===1?warehouses[0]:undefined);
  const balances=useData(()=>request<{warehouse:string;sku:string;available:number}[]>('/balances'),[],[]);
  const documents=useData(()=>request<InitialStockDocument[]>('/receiving/initial-stock?offset='+page*initialStockPageSize),[page],[]);
  const post=useDocument(request,'initial_stock',company);
  const existing=new Map(balances.data.filter(row=>row.warehouse===warehouse?.name).map(row=>[row.sku,row.available]));
  const lines=Object.entries(quantities).filter(([,quantity])=>quantity!=='')
    .map(([id,quantity])=>({ProductID:Number(id),Quantity:Number(quantity)}));
  const total=lines.reduce((sum,line)=>sum+line.Quantity,0);
  const valid=lines.every(line=>Number.isSafeInteger(line.Quantity)&&line.Quantity>0)&&total>0&&total<=initialStockLimit;
  const query=search.trim().toLowerCase();
  const products=catalog.products.filter(item=>(item.sku+' '+item.name).toLowerCase().includes(query));
  const printDocument=documents.data.find(item=>item.id===printID&&!item.reversed);

  return <>
    <Panel title="Ввод начальных остатков">
      <p>Укажите количество товаров, которые уже на складе и ещё не учтены в ERP.</p>
      <Feedback error={balances.error} message={message}/>
      {!warehouses.length&&<p>Для первичной приёмки нужен склад. <a {...link({screen:'Настройки',tab:'warehouses'})}>Открыть склады</a></p>}
      {!catalog.products.length&&<p>Добавьте товары в каталог, чтобы указать их остатки. <a {...link({screen:'Товары'})}>Открыть каталог</a></p>}
      {warehouses.length>0&&catalog.products.length>0&&<>
        <details className="shipment-add initial-stock-paste">
          <summary>Вставить количества из таблицы</summary>
          <Form label="Заполнить количества" secondary reset disabled={posting} onSubmit={async f=>{
            const pasted=readInitialStockQuantities(String(f.get('rows')??''),catalog.products);
            setQuantities(current=>({...current,...pasted}));
            setSearch('');
          }}>
            <label className="wide">Скопируйте два столбца с артикулами и количеством
              <textarea name="rows" required rows={3} maxLength={50000}/>
            </label>
          </Form>
        </details>
        <Form label="Добавить на склад" submitDisabled={!warehouse||!valid} onSubmit={async f=>{
          if(!warehouse||!valid) return;
          setPosting(true);
          try {
            const result=await post({DestinationID:warehouse.id,Reason:value(f,'reason')||'Начальные остатки',Lines:lines});
            setMessage('Добавлено '+numberText(total)+' шт. · документ № '+result.id);
            setQuantities({});
            setPrintID(result.id);
            setPage(0);
            balances.reload();
            documents.reload();
          } finally {
            setPosting(false);
          }
        }}>
          <label>Склад<select value={warehouse?.id??''} onChange={event=>setWarehouseID(Number(event.target.value))} required>
            <option value="">Выберите склад</option>
            {warehouses.map(item=><option key={item.id} value={item.id}>{item.name}</option>)}
          </select></label>
          <label>Основание<input name="reason" placeholder="Например, номер ведомости" maxLength={1000}/></label>
          <label>Поиск товара<input value={search} onChange={event=>setSearch(event.target.value)} placeholder="Название или артикул"/></label>
          <div className="initial-stock-products wide">
            <Table headers={['Артикул','Товар','Уже на складе, шт.','Добавить, шт.']} emptyMessage="Товары не найдены" rows={products.map(item=>[
              item.sku,item.name,!warehouse||balances.error?'—':balances.loading?'…':numberText(existing.get(item.sku)??0),
              <input key={item.id} type="number" min={1} max={initialStockLimit} step={1} aria-label={'Добавить '+item.sku+' шт.'}
                value={quantities[item.id]??''} onChange={event=>setQuantities(current=>({...current,[item.id]:event.target.value}))}/>,
            ])}/>
          </div>
          <strong className="wide">К добавлению {numberText(total)} шт.</strong>
          {total>initialStockLimit&&<div className="wide"><Feedback error="В один документ можно добавить до 50 000 экземпляров"/></div>}
        </Form>
      </>}
    </Panel>
    <Panel title="Документы первичной приёмки">
      <Feedback error={documents.error}/>
      <Table headers={['Документ','Дата','Склад','Основание','Экземпляров','Этикетки']}
        emptyMessage={documents.loading?'Загружаем документы…':'Начальные остатки пока не вносились'}
        rows={documents.data.slice(0,initialStockPageSize).map(item=>[
          '№ '+item.id,date(item.created_at),item.warehouse,item.reason,numberText(item.quantity),
          item.reversed?'Отменён':<button type="button" className="secondary" aria-label={'Этикетки документа № '+item.id}
            onClick={()=>setPrintID(item.id)}>Подготовить</button>,
        ])}/>
      <Pagination page={page} hasMore={documents.data.length>initialStockPageSize} loading={documents.loading}
        selectPage={next=>{setPage(next);setPrintID(0);}}/>
    </Panel>
    {printDocument&&<InitialStockLabels key={printDocument.id} document={printDocument} request={request}
      company={company} testMode={testMode}/>}
  </>;
}

function InitialStockLabels({document,request,company,testMode}:{
  document:InitialStockDocument; request:Request; company:number; testMode:boolean;
}) {
  const [part,setPart]=useState(0);
  const [format,setFormat]=useState<LabelFormat>('');
  const parts=Math.ceil(document.quantity/labelBatchSize);
  const offset=part*labelBatchSize;
  const count=Math.min(labelBatchSize,document.quantity-offset);
  return <Panel title={'Этикетки первичной приёмки № '+document.id}>
    <div className="form-grid">
      <LabelFormatField format={format} onChange={setFormat} testMode={testMode}/>
      {parts>1&&<label>Часть документа<select value={part} onChange={event=>setPart(Number(event.target.value))}>
        {Array.from({length:parts},(_,index)=><option key={index} value={index}>
          {index+1} из {parts} · этикетки {numberText(index*labelBatchSize+1)}–{numberText(Math.min((index+1)*labelBatchSize,document.quantity))}
        </option>)}
      </select></label>}
    </div>
    <LabelPreview key={part+':'+format} selection={{InitialStockDocumentID:document.id,Template:format,Offset:offset,Count:count}}
      request={request} company={company} quantity={count} filename={'initial-stock-'+document.id+'-'+(part+1)+'.pdf'}/>
  </Panel>;
}

function Move({request,catalog,company,kind,history=false,link}:Context&{kind:'move'|'writeoff';history?:boolean;link:LinkTo}) {
  const [units,setUnits]=useState<Unit[]>([]);
  const [doc,setDoc]=useState(0);
  const [posting,setPosting]=useState(false);
  const post=useDocument(request,kind,company);
  if(history) return <MovementHistory request={request}/>;
  const moving=kind==='move';
  const physicalWarehouses=catalog.warehouses.filter(warehouse=>!warehouse.is_virtual);
  const destinations=physicalWarehouses.filter(warehouse=>!units.some(unit=>unit.warehouse_id===warehouse.id));
  return <>
    <Panel title={moving?'Новое перемещение':'Списание'}>
      <Scanner individual disabled={posting} onCode={async code=>{
        const unit=await scanUnit(request,code);
        if(unit.status==='expected') throw new Error('Товар в пути. Сначала примите его по QR-коду.');
        if(unit.status!=='available') throw new Error('Экземпляр недоступен. Статус «'+statuses[unit.status]+'».');
        if(units.some(u=>u.id===unit.id)) throw new Error('Экземпляр уже добавлен');
        if(units.length>=500) throw new Error('До 500 экземпляров на документ');
        setUnits(current=>[...current,unit]);
      }}/>
      {units.length>0&&<Table headers={['QR-код','Товар','Текущий склад','Действие']} rows={units.map(u=>[
        <span className="mono">{u.code}</span>,u.name,u.warehouse,
        <button className="secondary" disabled={posting} onClick={()=>setUnits(old=>old.filter(i=>i.id!==u.id))}>Убрать</button>,
      ])}/>}
      <div className="movement-form">
        <Form label={moving?'Переместить':'Провести списание'} inline={moving} reset
          disabled={!units.length||(moving&&!destinations.length)} onSubmit={async f=>{
            setPosting(true);
            try {
              const result=await post({
                ...(moving?{DestinationID:Number(value(f,'target'))}:{SourceID:Number(value(f,'source')),Reason:value(f,'reason')}),
                Units:units.map(u=>({ID:u.id,Version:u.version})),
              });
              setDoc(result.id);
              setUnits(current=>current.filter(item=>!units.some(submitted=>submitted.id===item.id)));
            } finally {
              setPosting(false);
            }
          }}>
          {moving?<Select name="target" label="Склад назначения" items={destinations}/>:<>
            <Select name="source" label="Исходный склад" items={catalog.warehouses}/>
            <label>Основание<input name="reason" maxLength={1000} required/></label>
          </>}
        </Form>
        {moving&&units.length>0&&!destinations.length&&<p className="empty">
          {physicalWarehouses.length<2?'Добавьте склад назначения в «Настройки → Склады».':'Нет общего склада назначения для выбранных экземпляров.'}
        </p>}
      </div>
      <Feedback message={doc?'Проведён документ № '+doc:undefined}/>
      {moving&&doc>0&&<a className="back-link" {...link({tab:'history'})}>Открыть историю перемещений</a>}
    </Panel>
  </>;
}

type MovementEntry = {
  id:number; kind:'move'|'imported_move'; created_at:string; login:string; source:string|null;
  destination:string|null; quantity:number; reversed:boolean;
};
type MovedUnit = {id:number; code:string; sku:string; name:string; source:string|null; destination:string|null};
const movementPageSize = 25;
const movedUnitsPageSize = 50;

function Pagination({page,hasMore,loading,selectPage}:{
  page:number; hasMore:boolean; loading:boolean; selectPage:(page:number)=>void;
}) {
  return (page>0||hasMore)&&<div className="actions">
    <button className="secondary" disabled={loading||page===0} onClick={()=>selectPage(page-1)}>Назад</button>
    <span>Страница {page+1}</span>
    <button className="secondary" disabled={loading||!hasMore} onClick={()=>selectPage(page+1)}>Далее</button>
  </div>;
}

function MovementHistory({request}:{request:Request}) {
  const [page,setPage]=useState(0);
  const [expanded,setExpanded]=useState(0);
  const history=useData(()=>request<MovementEntry[]>('/movement-history?offset='+page*movementPageSize),[page],[]);
  return <Panel title="История перемещений">
    <Feedback error={history.error}/>
    {history.loading?<p role="status">Загружаем историю…</p>:!history.error&&(history.data.length>0?
      <div className="table-scroll"><table>
        <thead><tr>{['Документ','Когда','Откуда','Куда','Экземпляров','Автор','Состав'].map(title=><th key={title}>{title}</th>)}</tr></thead>
        <tbody>{history.data.slice(0,movementPageSize).map(entry=><Fragment key={entry.id}>
          <tr>
            <td>№ {entry.id}{(entry.reversed||entry.kind==='imported_move')&&
              <small className="movement-note">{entry.reversed?'Отменён':'Импорт'}</small>}</td>
            <td>{date(entry.created_at)}</td>
            <td>{entry.source??'Несколько складов'}</td>
            <td>{entry.destination??'—'}</td>
            <td>{numberText(entry.quantity)}</td>
            <td>{entry.login}</td>
            <td><button className="secondary" aria-expanded={expanded===entry.id}
              aria-label={(expanded===entry.id?'Скрыть':'Показать')+' экземпляры перемещения № '+entry.id}
              onClick={()=>setExpanded(expanded===entry.id?0:entry.id)}>
              {expanded===entry.id?'Скрыть':'Экземпляры'}
            </button></td>
          </tr>
          {expanded===entry.id&&<tr><td colSpan={7}>
            <MovementUnits request={request} id={entry.id}/>
          </td></tr>}
        </Fragment>)}</tbody>
      </table></div>:<p className="empty">Перемещений пока нет.</p>)}
    <Pagination page={page} hasMore={history.data.length>movementPageSize} loading={history.loading}
      selectPage={next=>{setExpanded(0);setPage(next);}}/>
  </Panel>;
}

function MovementUnits({request,id}:{request:Request;id:number}) {
  const [page,setPage]=useState(0);
  const units=useData(()=>request<MovedUnit[]>('/movement-history/'+id+'/units?offset='+page*movedUnitsPageSize),[id,page],[]);
  return <>
    <Feedback error={units.error}/>
    {units.loading?<p role="status">Загружаем экземпляры…</p>:!units.error&&
      <Table headers={['QR-код','Артикул','Товар','Откуда','Куда']}
        rows={units.data.slice(0,movedUnitsPageSize).map(unit=>[
          <span className="mono">{unit.code}</span>,unit.sku,unit.name,unit.source??'—',unit.destination??'—',
        ])}/>}
    <Pagination page={page} hasMore={units.data.length>movedUnitsPageSize} loading={units.loading} selectPage={setPage}/>
  </>;
}
type LabelFormat = ''|'product_a4'|'code128';
type LabelSelection = {Template:LabelFormat} & (
  {ShipmentID:number; ProductID:number; Offset:number; Count:number} |
  {InitialStockDocumentID:number; Offset:number; Count:number} | {UnitIDs:number[]}
);
type LabelShipment = {id:number; reference:string; quantity:number};
type LabelProduct = Product & {quantity:number};
type LabelPrint = {
  id:number; shipment_id:number|null; reference:string|null; selected_sku:string|null; print_offset:number|null;
  unit_code:string|null; template_version:number; quantity:number; printed_at:string; login:string; print_count:number;
};
const labelBatchSize = 500;
const labelHistoryPageSize = 25;
const numberText = (n:number) => n.toLocaleString('ru-RU');
const printedFormats:Record<number,string> = {1:'Code 128 · 70 × 40 мм',2:'QR · 70 × 40 мм',3:'A4 · прежний шаблон',4:'A4 · товарные'};

function LabelFormatField({format,onChange,testMode,allowCode128=false}:{
  format:LabelFormat; onChange:(format:LabelFormat)=>void; testMode:boolean; allowCode128?:boolean;
}) {
  if(testMode) {
    return <label>Формат<select value="" disabled><option value="">{printedFormats[4]}</option></select></label>;
  }
  return <label>Формат
    <select value={format} onChange={event=>onChange(event.target.value as LabelFormat)}>
      <option value="">{printedFormats[2]}</option>
      {allowCode128&&<option value="code128">{printedFormats[1]}</option>}
      <option value="product_a4">{printedFormats[4]}</option>
    </select>
  </label>;
}

function LabelPreview({selection,request,company,quantity,filename,onHistory,onRefresh}:{
  selection:LabelSelection; request:Request; company:number; quantity:number; filename:string;
  onHistory?:()=>void; onRefresh?:()=>void;
}) {
  const [preview,setPreview]=useState<{url:string; hash:string; key:string}>();
  const [opened,setOpened]=useState(false);
  const [confirmed,setConfirmed]=useState(false);
  const [busy,setBusy]=useState<'prepare'|'confirm'>();
  const [error,setError]=useState('');
  const pending=useRef<AbortController>();
  const currentURL=useRef('');
  useEffect(()=>()=>{pending.current?.abort();URL.revokeObjectURL(currentURL.current);},[]);

  async function prepare() {
    const controller=new AbortController();
    pending.current=controller;
    setBusy('prepare');setError('');
    try {
      const response=await fetch('/api/labels/preview?company='+company,{
        method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(selection),signal:controller.signal,
      });
      if(!response.ok) throw new Error((await response.json()).error??'Не удалось подготовить PDF');
      const hash=response.headers.get('X-Label-Hash');
      if(!hash) throw new Error('Не удалось подготовить PDF');
      const blob=await response.blob();
      if(controller.signal.aborted) return;
      URL.revokeObjectURL(currentURL.current);
      currentURL.current=URL.createObjectURL(blob);
      setPreview({url:currentURL.current,hash,key:newKey()});
    } catch (error) {
      if(!controller.signal.aborted) setError(errorText(error));
    } finally {
      if(!controller.signal.aborted) setBusy(undefined);
    }
  }

  async function confirm() {
    if(!preview) return;
    setBusy('confirm');setError('');
    try {
      await request('/labels/printed',{...selection,Hash:preview.hash},'POST',preview.key);
      setConfirmed(true);
    } catch(error) {
      setError(errorText(error));
    } finally {
      setBusy(undefined);
    }
  }

  return <div className="label-preview">
    {!preview?<div className="actions">
      <button type="button" disabled={!!busy} aria-busy={busy==='prepare'} onClick={prepare}>
        <span className="button-label">Подготовить PDF</span>
      </button>
      <span>{numberText(quantity)} шт.</span>
    </div>:<>
      <div className="actions">
        <a className="button" href={preview.url} target="_blank" rel="noreferrer" onClick={()=>setOpened(true)}>Открыть PDF для печати</a>
        <a className="button secondary" href={preview.url} download={filename} onClick={()=>setOpened(true)}>Скачать PDF</a>
        {opened&&!confirmed&&<button type="button" className="secondary" disabled={!!busy}
          aria-busy={busy==='confirm'} onClick={confirm}><span className="button-label">Подтвердить печать</span></button>}
        {confirmed&&onHistory&&<button type="button" className="secondary" onClick={onHistory}>Перейти в историю</button>}
      </div>
      {!confirmed&&<small>Печатайте в масштабе 100%. После печати нажмите «Подтвердить печать».</small>}
    </>}
    <Feedback error={error} message={confirmed?'Печать записана в историю':undefined}/>
    {error&&onRefresh&&<button type="button" className="secondary" onClick={onRefresh}>Обновить состав</button>}
  </div>;
}

function UnitLabel({unit,request,company,testMode}:{unit:Unit;request:Request;company:number;testMode:boolean}) {
  const allowCode128=!testMode&&!/^.+-[0-9]{3,}-[A-Z]{2,}[0-9]{3}$/.test(unit.code);
  const [format,setFormat]=useState<LabelFormat>(allowCode128?'code128':'');
  return <div className="label-config">
    <LabelFormatField format={format} onChange={setFormat} testMode={testMode} allowCode128={allowCode128}/>
    <LabelPreview key={format} selection={{UnitIDs:[unit.id],Template:format}} request={request}
      company={company} quantity={1} filename={'label-'+unit.id+'.pdf'}/>
  </div>;
}

function ShipmentLabels({request,company,testMode,shipment,onHistory}:{
  request:Request; company:number; testMode:boolean; shipment:LabelShipment; onHistory:()=>void;
}) {
  const products=useData(()=>request<LabelProduct[]>('/labels/shipments/'+shipment.id),[shipment.id],[]);
  const [product,setProduct]=useState(0);
  const [format,setFormat]=useState<LabelFormat>('');
  const [part,setPart]=useState(0);
  const chosen=products.data.find(item=>item.id===product);
  const total=chosen?.quantity??products.data.reduce((sum,item)=>sum+item.quantity,0);
  const parts=Math.ceil(total/labelBatchSize);
  const activePart=Math.min(part,Math.max(0,parts-1));
  const offset=activePart*labelBatchSize;
  const quantity=Math.min(labelBatchSize,total-offset);
  return <>
    <Feedback error={products.error}/>
    {products.loading?<p role="status">Загружаем состав…</p>:total>0?<div className="label-config">
      <div className="form-grid">
        {products.data.length>1&&<label>Товары
          <select value={chosen?.id??0} onChange={event=>{setProduct(Number(event.target.value));setPart(0);setFormat('');}}>
            <option value={0}>Вся поставка · {numberText(products.data.reduce((sum,item)=>sum+item.quantity,0))} шт.</option>
            {products.data.map(item=><option key={item.id} value={item.id}>{item.sku} · {item.name} · {numberText(item.quantity)} шт.</option>)}
          </select>
        </label>}
        <LabelFormatField format={format} onChange={setFormat} testMode={testMode}/>
        {parts>1&&<label>Часть поставки
          <select value={activePart} onChange={event=>setPart(Number(event.target.value))}>
            {Array.from({length:parts},(_,index)=><option key={index} value={index}>
              {index+1} из {parts} · этикетки {numberText(index*labelBatchSize+1)}–{numberText(Math.min((index+1)*labelBatchSize,total))}
            </option>)}
          </select>
        </label>}
      </div>
      <LabelPreview key={[chosen?.id??0,format,offset,quantity].join(':')}
        selection={{ShipmentID:shipment.id,ProductID:chosen?.id??0,Template:format,Offset:offset,Count:quantity}}
        request={request} company={company} quantity={quantity} filename={'labels-'+shipment.id+'-'+(activePart+1)+'.pdf'}
        onHistory={onHistory} onRefresh={products.reload}/>
    </div>:!products.error&&<p className="empty">В поставке сейчас нет экземпляров для печати.</p>}
  </>;
}

function PrintFile({job,company,request,onPrinted}:{
  job:LabelPrint; company:number; request:Request; onPrinted:()=>void;
}) {
  const [opened,setOpened]=useState(false);
  const repeatKey=useRef('');
  return <div className="label-history-actions">
    <a className="button secondary" href={'/api/labels/'+job.id+'/pdf?company='+company} target="_blank" rel="noreferrer"
      aria-label={'Открыть PDF № '+job.id} onClick={()=>setOpened(true)}>Открыть PDF</a>
    {opened&&<Form label="Подтвердить повтор" secondary onSubmit={async()=>{
      repeatKey.current ||= newKey();
      await request('/labels/'+job.id+'/confirm',{},'POST',repeatKey.current);
      repeatKey.current='';
      setOpened(false);
      onPrinted();
    }}/>}
  </div>;
}

function LabelHistory({company,request}:{company:number;request:Request}) {
  const [page,setPage]=useState(0);
  const [message,setMessage]=useState('');
  const jobs=useData(()=>request<LabelPrint[]>('/labels/history?offset='+page*labelHistoryPageSize),[page],[]);
  return <Panel title="История печати">
    <Feedback error={jobs.error} message={message}/>
    {jobs.loading?<p role="status">Загружаем историю…</p>:!jobs.error&&<Table
      headers={['Источник','Формат','Этикеток','Последняя печать','Печатей','Файл']}
      emptyMessage="Подтверждённых печатей пока нет"
      rows={jobs.data.slice(0,labelHistoryPageSize).map(job=>[
        <div className="label-history-cell">
          <strong>{job.reference??job.unit_code??'PDF № '+job.id}</strong>
          {job.reference&&job.print_offset!==null&&<small>
            {job.selected_sku&&job.selected_sku+' · '}Этикетки {numberText(job.print_offset+1)}–{numberText(job.print_offset+job.quantity)}
          </small>}
        </div>,
        printedFormats[job.template_version],numberText(job.quantity),
        <div className="label-history-cell">{date(job.printed_at)}<small>{job.login}</small></div>,
        numberText(job.print_count),
        <PrintFile key={job.id} job={job} company={company} request={request}
          onPrinted={()=>{setMessage('Повторная печать отмечена');jobs.reload();}}/>,
      ])}/>}
    {(page>0||jobs.data.length>labelHistoryPageSize)&&<div className="actions">
      <button className="secondary" disabled={page===0||jobs.loading} onClick={()=>{setPage(page-1);setMessage('');}}>Назад</button>
      <span>Страница {page+1}</span>
      <button className="secondary" disabled={jobs.data.length<=labelHistoryPageSize||jobs.loading}
        onClick={()=>{setPage(page+1);setMessage('');}}>Далее</button>
    </div>}
  </Panel>;
}

function LabelPreparation({request,company,testMode,shipment,selectShipment,onHistory}:{
  request:Request; company:number; testMode:boolean; shipment:number; selectShipment:(id:number)=>void; onHistory:()=>void;
}) {
  const shipments=useData(()=>request<LabelShipment[]>('/labels/shipments'),[],[]);
  const selected=shipments.data.find(item=>item.id===shipment);
  return <Panel title="Этикетки по поставке">
    <Feedback error={shipments.error}/>
    {shipments.loading?<p role="status">Загружаем поставки…</p>:!shipments.error&&<>
      {shipments.data.length>0?<label className="label-shipment">Поставка
        <select value={selected?.id??''} onChange={event=>selectShipment(Number(event.target.value))}>
          <option value="">Выберите поставку</option>
          {shipments.data.map(item=><option key={item.id} value={item.id}>{item.reference} · {numberText(item.quantity)} шт.</option>)}
        </select>
      </label>:<p className="empty">Нет поставок с экземплярами в пути или остатками на складе.</p>}
      {shipment>0&&!selected&&<p className="empty">В выбранной поставке сейчас нет экземпляров для печати.</p>}
      {selected&&<ShipmentLabels key={selected.id} shipment={selected} request={request} company={company}
        testMode={testMode} onHistory={onHistory}/>}
    </>}
  </Panel>;
}
function PaymentSelect({name,label,filter=false,current,onChange}:{
  name:string; label:string; filter?:boolean; current?:string; onChange?:(status:string)=>void;
}) {
  return <label>{label}<select name={name} value={current} onChange={onChange?e=>onChange(e.target.value):undefined}>
    {filter&&<option value="">Все</option>}{Object.entries(paymentNames).map(([v,n])=><option key={v} value={v}>{n}</option>)}
  </select></label>;
}

type ShipmentCharge = 'goods'|'logistics';
type Shipment = ReceiptCounts & {
  id:number; reference:string; shipment_date:string|null; annex_number:string|null; annex_locked:boolean; can_plan:boolean;
} & Record<`${ShipmentCharge}_payment`,string>
  & Record<`${ShipmentCharge}_cost_cny`|`${ShipmentCharge}_exchange_rate`|`${ShipmentCharge}_paid_rub`,string|null>;

const shipmentChargeNames = {goods:'товара',logistics:'доставки'};

function shipmentDecimal(value:string) {
  const [whole,fraction]=value.split('.');
  return whole.replace(/\B(?=(\d{3})+(?!\d))/g,'\u00a0')+(fraction?','+fraction:'');
}

function ShipmentCostField({charge,defaultValue,required=false,autoFocus=false}:{
  charge:ShipmentCharge; defaultValue?:string; required?:boolean; autoFocus?:boolean;
}) {
  return <label>Стоимость {shipmentChargeNames[charge]}, ¥
    <input name={charge+'_cost_cny'} inputMode="decimal" pattern="[0-9]{1,14}([.,][0-9]{1,2})?"
      defaultValue={defaultValue} placeholder="0,00" required={required} autoFocus={autoFocus}/>
  </label>;
}

function ShipmentAmount({shipment,charge}:{shipment:Shipment;charge:ShipmentCharge}) {
  const cost=shipment[`${charge}_cost_cny`];
  const rate=shipment[`${charge}_exchange_rate`];
  const paidRub=shipment[`${charge}_paid_rub`];
  return <>
    <strong>{cost===null?'—':shipmentDecimal(cost)+' ¥'}</strong>
    {paidRub!==null&&rate!==null&&<small>{shipmentDecimal(paidRub)} ₽ · курс {shipmentDecimal(rate)} ₽/¥</small>}
  </>;
}

function ShipmentPayment({shipment,charge,request,onSaved}:{
  shipment:Shipment; charge:ShipmentCharge; request:Request; onSaved:()=>void;
}) {
  const field=`${charge}_payment` as const;
  const currentStatus=paymentStatus(shipment[field]);
  const costField=`${charge}_cost_cny` as const;
  const cost=shipment[costField];
  const rate=shipment[`${charge}_exchange_rate`];
  const [editing,setEditing]=useState(false);
  const [status,setStatus]=useState(currentStatus);
  if(editing) return <div className="shipment-payment-editor">
    <Form label="Сохранить" cancel={{label:'Отмена',onClick:()=>setEditing(false)}} onSubmit={async f=>{
      const newCost=value(f,costField);
      await request('/shipments/'+shipment.id,{
        Field:field,
        Status:status,
        ...(newCost!==(cost??'')?{CostCNY:newCost}:{}),
        ...(status==='paid'?{ExchangeRate:value(f,'exchange_rate')}:{}),
      },'PATCH');
      setEditing(false);
      onSaved();
    }}>
      <ShipmentCostField charge={charge} defaultValue={cost??''} required={status==='paid'} autoFocus/>
      <PaymentSelect name="status" label="Статус оплаты" current={status} onChange={setStatus}/>
      {status==='paid'&&<label>Курс оплаты, ₽ за 1 ¥
        <input name="exchange_rate" inputMode="decimal" pattern="[0-9]{1,6}([.,][0-9]{1,6})?"
          defaultValue={rate??''} placeholder="Курс на момент оплаты" required/>
      </label>}
    </Form>
  </div>;

  return <div className="shipment-payment">
    <ShipmentAmount shipment={shipment} charge={charge}/>
    <small>{paymentNames[currentStatus]}</small>
    <button type="button" className="secondary" aria-label={'Изменить оплату '+shipmentChargeNames[charge]+' · '+shipment.reference}
      onClick={()=>{setStatus(currentStatus);setEditing(true);}}>Изменить</button>
  </div>;
}

function Shipments(ctx:Context&{
  tab:string;shipment:number;selectShipment:(id:number)=>void;onCreated:(id:number)=>void;link:LinkTo;
}) {
  if(ctx.tab==='create') return <NewShipment request={ctx.request} onCreated={ctx.onCreated} link={ctx.link}/>;
  return <ShipmentWorkspace {...ctx}/>;
}

function NewShipment({request,onCreated,link}:{request:Request;onCreated:(id:number)=>void;link:LinkTo}) {
  return <Panel title="Новая поставка">
    <Form label="Создать поставку" onSubmit={async f=>{
      const result=await request<{id:number}>('/shipments',{
        Reference:value(f,'reference'),ShipmentDate:value(f,'shipment_date'),
        AnnexNumber:value(f,'annex_number'),
        GoodsCostCNY:value(f,'goods_cost_cny'),LogisticsCostCNY:value(f,'logistics_cost_cny'),
      });
      onCreated(result.id);
    }}>
      <label>Номер приложения<input name="annex_number" maxLength={40} placeholder="Например, DOC-20260601" autoFocus/></label>
      <label>Название поставки<input name="reference" maxLength={150}/></label>
      <label>Дата поставки<input name="shipment_date" type="date"/></label>
      <ShipmentCostField charge="goods"/>
      <ShipmentCostField charge="logistics"/>
    </Form>
    <a className="back-link" {...link({tab:'register',shipment:0})}>← К реестру поставок</a>
  </Panel>;
}

function ShipmentWorkspace(ctx:Context&{tab:string;shipment:number;selectShipment:(id:number)=>void;link:LinkTo}) {
  const {request,tab,shipment,link}=ctx;
  const list=useData(()=>request<Shipment[]>('/shipments'),[],[]);
  const selected=list.data.find(entry=>entry.id===shipment);
  return <>
    <Feedback error={list.error}/>
    {list.loading&&list.data.length===0?<p role="status">Загружаем поставки…</p>:!list.error&&(
      tab==='payments'?<ShipmentPayments list={list.data} selected={selected} selectShipment={ctx.selectShipment}
        request={request} link={link} onSaved={list.reload}/>:
      shipment===0?<ShipmentRegistry shipments={list.data} link={link}/>:
      selected?<ShipmentCard key={shipment} {...ctx} entry={selected} onUpdated={list.reload}/>:
      <Panel title="Поставка не найдена"><a {...link({tab:'register',shipment:0})}>К реестру поставок</a></Panel>
    )}
  </>;
}

function paymentStatus(value:string) {
  return value==='unknown'?'unpaid':value;
}

function shipmentDate(value:string|null) {
  return value?value.slice(0,10).split('-').reverse().join('.'):'—';
}

function shipmentProgress(entry:ReceiptCounts) {
  const total=entry.expected_count+entry.received_count;
  return total===0?'Состав не добавлен':numberText(entry.received_count)+' из '+numberText(total)+' шт. принято';
}

function ShipmentRegistry({shipments,link}:{shipments:Shipment[];link:LinkTo}) {
  const [query,setQuery]=useState('');
  const matching=shipments.filter(entry=>entry.can_plan&&
    (entry.reference+' '+entry.id+' '+(entry.annex_number??'')).toLowerCase().includes(query.trim().toLowerCase()));
  const hasArchive=shipments.some(entry=>!entry.can_plan);
  return <Panel title="Текущие поставки">
    <div className="section-tools">
      <label className="search">Поиск<input value={query} onChange={event=>setQuery(event.target.value)} placeholder="Номер или название"/></label>
      {hasArchive&&<a className="button secondary" {...link({screen:'Архив импорта',tab:'lots'})}>Архив партий</a>}
    </div>
    <Table headers={['Поставка','Дата','Приёмка','Оплата товара','Оплата доставки']}
      emptyMessage={query.trim()?'Поставки не найдены':'Текущих поставок пока нет'}
      rows={matching.map(entry=>[
        <a className="record-link" {...link({tab:'register',shipment:entry.id})}>{entry.reference}
          <small>№ {entry.id}{entry.annex_number&&entry.annex_number!==entry.reference?' · '+entry.annex_number:''}</small></a>,
        shipmentDate(entry.shipment_date),shipmentProgress(entry),
        paymentNames[paymentStatus(entry.goods_payment)],paymentNames[paymentStatus(entry.logistics_payment)],
      ])}/>
    {!query.trim()&&matching.length===0&&<a className="button" {...link({tab:'create'})}>Создать поставку</a>}
  </Panel>;
}

function ShipmentPayments({list,selected,selectShipment,request,link,onSaved}:{
  list:Shipment[];selected?:Shipment;selectShipment:(id:number)=>void;request:Request;link:LinkTo;onSaved:()=>void;
}) {
  const [goods,setGoods]=useState('');
  const [logistics,setLogistics]=useState('');
  const [message,setMessage]=useState<{shipment:number;text:string}>();
  const choices=list.filter(entry=>
    (!goods||paymentStatus(entry.goods_payment)===goods)&&(!logistics||paymentStatus(entry.logistics_payment)===logistics));
  const groups=[{label:'Текущие поставки',items:choices.filter(entry=>entry.can_plan)},
    {label:'Архив импорта',items:choices.filter(entry=>!entry.can_plan)}];
  return <>
    <Panel title="Выбор поставки для оплаты">
      <div className="form-grid">
        <PaymentSelect name="goods" label="Оплата товара" filter current={goods} onChange={setGoods}/>
        <PaymentSelect name="logistics" label="Оплата доставки" filter current={logistics} onChange={setLogistics}/>
        <label>Поставка
          <select value={selected?.id??''} onChange={event=>selectShipment(Number(event.target.value))}>
            <option value="">Выберите поставку</option>
            {selected&&!choices.some(entry=>entry.id===selected.id)&&
              <option value={selected.id}>{selected.reference}</option>}
            {groups.filter(group=>group.items.length).map(group=><optgroup key={group.label} label={group.label}>
              {group.items.map(entry=><option key={entry.id} value={entry.id}>{entry.reference} · № {entry.id}</option>)}
            </optgroup>)}
          </select>
        </label>
      </div>
      {!choices.length&&<p className="empty">С этими статусами нет поставок.</p>}
    </Panel>
    {selected&&<>
      <div className="section-tools">
        <strong>{selected.reference} · № {selected.id}</strong>
        <a className="back-link" {...link(selected.can_plan?{tab:'register',shipment:selected.id}:{screen:'Архив импорта',tab:'lots'})}>
          {selected.can_plan?'К карточке поставки':'К архиву партий'}
        </a>
      </div>
      <Feedback message={message?.shipment===selected.id?message.text:undefined}/>
      <div className="columns">
        {(['goods','logistics'] as const).map(charge=><Panel key={selected.id+':'+charge} title={charge==='goods'?'Оплата товара':'Оплата доставки'}>
          <ShipmentPayment shipment={selected} charge={charge} request={request} onSaved={()=>{
            setMessage({shipment:selected.id,text:charge==='goods'?'Оплата товара сохранена':'Оплата доставки сохранена'});
            onSaved();
          }}/>
        </Panel>)}
      </div>
    </>}
  </>;
}

function ShipmentCard({entry,request,catalog,company,link,onUpdated}:Context&{
  entry:Shipment;link:LinkTo;onUpdated:()=>void;
}) {
  const [expectedPage,setExpectedPage]=useState(0);
  const [receivedPage,setReceivedPage]=useState(0);
  const [message,setMessage]=useState('');
  const [editingAnnex,setEditingAnnex]=useState(false);
  const receipt=useReceipt(request,entry.id,expectedPage,receivedPage);
  const detail=receipt.data;
  const add=useOperation<{ok:boolean}>(request,'/receiving/shipments/'+entry.id+'/plan','erp-receiving:'+company+':'+entry.id);
  const counts=detail??entry;
  const hasUnits=counts.expected_count+counts.received_count>0;
  return <>
    <a className="back-link" {...link({tab:'register',shipment:0})}>← К реестру поставок</a>
    <Panel title={entry.reference}>
      <p className="muted">Поставка № {entry.id}{entry.shipment_date?' · '+shipmentDate(entry.shipment_date):''}</p>
      <dl className="shipment-overview">
        <div><dt>Приёмка</dt><dd>{entry.can_plan?shipmentProgress(counts):'Архив импорта'}</dd></div>
        {entry.annex_number&&<div><dt>Номер приложения</dt><dd>{entry.annex_number}</dd></div>}
        {(['goods','logistics'] as const).map(charge=><div key={charge}>
          <dt>{charge==='goods'?'Товар':'Доставка'}</dt>
          <dd><ShipmentAmount shipment={entry} charge={charge}/><small>{paymentNames[paymentStatus(entry[`${charge}_payment`])]}</small></dd>
        </div>)}
      </dl>
      {(!entry.annex_number||editingAnnex)&&<Form label={hasUnits?'Сохранить номер и обновить QR':'Сохранить номер'}
        cancel={entry.annex_number?{label:'Отмена',onClick:()=>setEditingAnnex(false)}:undefined}
        onSubmit={async f=>{
          await request('/shipments/'+entry.id+'/annex',{AnnexNumber:value(f,'annex_number')},'PATCH');
          setEditingAnnex(false);
          setMessage(hasUnits?'Номер приложения сохранён. Коды экземпляров обновлены.':'Номер приложения сохранён');
          receipt.reload();
          onUpdated();
        }}>
        <label>Номер приложения<input name="annex_number" maxLength={40} required defaultValue={entry.annex_number??''}
          placeholder="Например, DOC-20260601"/></label>
      </Form>}
      <div className="actions">
        {entry.annex_number&&!entry.annex_locked&&!editingAnnex&&
          <button type="button" className="secondary" onClick={()=>setEditingAnnex(true)}>Изменить номер приложения</button>}
        {entry.can_plan&&counts.expected_count>0&&<a className="button" {...link({screen:'Приёмка',shipment:entry.id})}>Открыть приёмку</a>}
        {(hasUnits||!entry.can_plan)&&<a className="button secondary" {...link({screen:'Этикетки',shipment:entry.id})}>Этикетки</a>}
        <a className="button secondary" {...link({tab:'payments',shipment:entry.id})}>Оплата поставки</a>
        {!entry.can_plan&&<a className="button secondary" {...link({screen:'Архив импорта',tab:'lots'})}>Архив партий и расходов</a>}
      </div>
    </Panel>
    <Feedback error={receipt.error} message={message}/>
    {entry.can_plan&&detail&&<>
      <Panel title="Состав поставки">
        <details className="shipment-add" open={!hasUnits}>
          <summary>Добавить товар</summary>
          <Form label="Добавить в поставку" reset disabled={!entry.annex_number} onSubmit={async f=>{
            const quantity=Number(value(f,'quantity'));
            await add({ProductID:Number(value(f,'product')),Quantity:quantity,Codes:[]});
            setMessage('Добавлено в поставку · '+numberText(quantity)+' шт. в пути');
            setExpectedPage(0);
            receipt.reload();
            onUpdated();
          }}>
            <Select name="product" label="Товар" items={catalog.products.map(product=>({...product,name:catalogNumber(product.catalog_number)+' · '+product.sku+' · '+product.name}))}/>
            <label>Количество<input name="quantity" type="number" min={1} max={50000} defaultValue={1} required/></label>
            <p className="muted wide">{entry.annex_number
              ?'Коды экземпляров начнутся с '+entry.annex_number+'.'
              :'Укажите номер приложения в карточке поставки, чтобы выдать QR-коды.'}</p>
          </Form>
        </details>
      </Panel>
      {hasUnits&&<div className="columns receipt-lists">
        <ReceiptList title="В пути" units={detail.expected} count={detail.expected_count} page={expectedPage} setPage={setExpectedPage}/>
        <ReceiptList title="Принято на склад" units={detail.received} count={detail.received_count} page={receivedPage} setPage={setReceivedPage}/>
      </div>}
    </>}
    {entry.can_plan&&receipt.loading&&!detail&&<p role="status">Загружаем состав…</p>}
  </>;
}

function ImportArchive({request,company,catalog,section}:Context&{section:ArchiveSection}) {
  const summary=useData(()=>request<Row[]>('/import-archive'),[],[]);
  const store=summary.data[0];
  if(summary.loading) return <p>Загрузка…</p>;
  if(!store) return <Panel title="Архив импорта"><Feedback error={summary.error}/>{!summary.error&&<p>Для этой компании импортов пока нет.</p>}</Panel>;
  return <>
    <div className="section-tools">
      <small>{text(store.name)} · {text(store.products)} товаров · {text(store.lots)} партий · {text(store.units)} экземпляров</small>
      <a className="button secondary" href={'/api/import-archive/backup?company='+company}>Скачать архив JSON</a>
    </div>
    <ArchiveRecords key={section} section={section} request={request} company={company} products={catalog.products}/>
  </>;
}

function ArchiveRecords({section,request,company,products}:{
  section:ArchiveSection; request:Request; company:number; products:Product[];
}) {
  const records=useData(()=>request<Row[]>('/import-archive/'+section),[],[]);
  const rows=records.data;
  let content:ReactNode;
  switch(section) {
    case 'catalog':
      content=<ArchiveCatalog products={rows as ArchiveProduct[]} company={company} savePhoto={async(sku,photo)=>{
        await request('/import-archive/photos/'+encodeURIComponent(sku),{Photo:photo},'PUT');
      }}/>;
      break;
    case 'lots':
      content=<ArchiveLots lots={rows as ArchiveLot[]} products={products}/>;
      break;
    case 'sales':
      content=<Table headers={['Месяц','Канал','Артикул','Товар','Продано, шт.','Возвращено, шт.','Продажи, ₽','Возвраты, ₽','Источник']}
        rows={rows.map(row=>['month','shop','sku','name','sold','returned','salesRub','returnsRub','source'].map(key=>text(row[key])))}/>;
      break;
    case 'fees':
      content=<Table headers={['Месяц','Артикул','Комиссия','Баллы','Партнёры','Выручка']}
        rows={rows.map(row=>['month','sku','commission','points','partners','revenue'].map(key=>text(row[key])))}/>;
  }
  return <Panel title={importArchiveSections.find(item=>item.id===section)!.label}>
    <Feedback error={records.error}/>{records.loading?<p>Загрузка…</p>:records.error?null:content}
  </Panel>;
}

function RoleSelect() {
  return <label>Роль<select name="role"><option value="warehouse">Склад</option><option value="admin">Администратор</option></select></label>;
}
function Settings(ctx:Context&{tab:string;user:User;reloadUser:()=>void}) {
  switch(ctx.tab) {
    case 'warehouses':return <WarehouseSettings {...ctx}/>;
    case 'users':return ctx.admin&&<AccessSettings request={ctx.request}/>;
    case 'documents':return <DocumentSettings {...ctx}/>;
    case 'audit':return ctx.admin&&<AuditSettings request={ctx.request}/>;
    case 'companies':return ctx.user.system_admin&&<CompanySettings user={ctx.user} reloadUser={ctx.reloadUser}/>;
    default:return <Panel title="Доступ к компании"><p>У вашей учётной записи пока нет доступа к компании.</p></Panel>;
  }
}

function WarehouseSettings({catalog,admin,request,refresh}:Context) {
  return <Panel title="Склады">
    <Table headers={['Название']} rows={catalog.warehouses.map(w=>[w.name])}/>
    {admin&&<Form label="Добавить склад" reset onSubmit={async f=>{
      await request('/catalog/warehouses',{Name:value(f,'name')});
      refresh();
    }}><label>Название склада<input name="name" required maxLength={120}/></label></Form>}
  </Panel>;
}

function AccessSettings({request}:{request:Request}) {
  const users=useData(()=>request<Row[]>('/users'),[],[]);
  return <>
    <Panel title="Доступ к компании">
      <Feedback error={users.error}/>
      <Table headers={['Пользователь','Роль']} rows={users.data.map(u=>[text(u.login),u.role==='admin'?'Администратор':'Склад'])}/>
    </Panel>
    <div className="columns">
      <Panel title="Новый пользователь">
        <Form label="Создать пользователя" reset onSubmit={async f=>{
          await request('/users',{Login:value(f,'login'),Password:String(f.get('password')),Role:value(f,'role')});
          users.reload();
        }}>
          <label>Логин<input name="login" required maxLength={100}/></label>
          <label>Пароль<input name="password" type="password" required minLength={12} maxLength={256} autoComplete="new-password"/></label>
          <RoleSelect/>
        </Form>
      </Panel>
      <Panel title="Назначение роли">
        <Form label="Назначить роль" reset onSubmit={async f=>{
          await request('/memberships',{Login:value(f,'login'),Role:value(f,'role')});
          users.reload();
        }}>
          <label>Логин существующего пользователя<input name="login" required maxLength={100}/></label>
          <RoleSelect/>
        </Form>
      </Panel>
    </div>
  </>;
}

function DocumentSettings({request,company,admin}:Context) {
  const documents=useData(()=>request<Row[]>('/documents'),[],[]);
  const post=useDocument(request,'correct',company);
  const [message,setMessage]=useState('');
  return <Panel title="Складские документы">
    {admin&&<details className="shipment-add">
      <summary>Исправить документ</summary>
      <Form label="Провести корректировку" reset onSubmit={async f=>{
        const result=await post({ReversesDocumentID:Number(value(f,'document')),Reason:value(f,'reason')});
        setMessage('Проведена корректировка № '+result.id);
        documents.reload();
      }}>
        <label>Номер исходного документа<input name="document" type="number" min={1} required/></label>
        <label>Причина<input name="reason" required maxLength={1000}/></label>
      </Form>
      <Feedback message={message}/>
    </details>}
    <Feedback error={documents.error}/>
    <Table headers={['№','Дата','Операция','Основание','Экземпляров','Автор']}
      rows={documents.data.map(r=>[text(r.id),date(r.created_at),operations[text(r.kind)],text(r.reason),text(r.quantity),text(r.login)])}/>
  </Panel>;
}

function AuditSettings({request}:{request:Request}) {
  const audit=useData(()=>request<Row[]>('/audit'),[],[]);
  return <Panel title="Журнал аудита">
    <Feedback error={audit.error}/>
    <Table headers={['Дата','Автор','Действие','Детали']} rows={audit.data.map(r=>[date(r.created_at),text(r.login),text(r.action),text(r.detail)])}/>
  </Panel>;
}

function CompanySettings({user,reloadUser}:{user:User;reloadUser:()=>void}) {
  const [message,setMessage]=useState('');
  const legalEntities=new Map(user.companies.map(c=>[c.catalog_company_id,c.catalog_company_name]));
  return <>
    <Panel title="Юрлица">
      <Table headers={['Название']} rows={Array.from(legalEntities.values(),name=>[name])}/>
    </Panel>
    <Panel title="Новое юрлицо">
      <Form label="Добавить юрлицо" reset onSubmit={async f=>{
        await api('/companies',{Name:value(f,'name')});
        setMessage('Юрлицо добавлено');
        reloadUser();
      }}>
        <label>Название юрлица<input name="name" required maxLength={120}/></label>
      </Form>
      <Feedback message={message}/>
    </Panel>
  </>;
}

createRoot(document.getElementById('root')!).render(<App/>);

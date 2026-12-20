import { useState, type ChangeEvent } from 'react';
import { photoJPEG } from './photo';

export type ArchiveProduct = {
  sku:string; name:string; url?:string; description?:string; notes?:string;
  hasPhoto:boolean; shop?:string; technicalSource?:string;
};
type LotItem = {sku:string; qty:number; price:number; weight:number};
export type ArchiveLot = {
  id:string; date:string; items:LotItem[]; charges:number[]; goodsRate:number; freightRate:number;
  localExpenses?:number; expenseDetails?:Record<string,number>; expenseNote?:string;
  supplier?:string; document?:string; notes?:string;
};

const money = new Intl.NumberFormat('ru-RU',{maximumFractionDigits:2});
const precision = new Intl.NumberFormat('ru-RU',{maximumFractionDigits:6});
const number = new Intl.NumberFormat('ru-RU');
const freightLabels = ['Автодоставка','Море','Ж/д','Прочая логистика'];
const localLabels:Record<string,string> = {
  B:'Автодоставка',C:'Море',D:'Ж/д',E:'Брокер',F:'Прочие расходы',
  G:'Пошлина',H:'Таможенные платежи',I:'Спорный платёж',
};

function marketplaceLink(value?:string) {
  const match=value?.match(/https?:\/\/[^\s<>"']+/i);
  if(!match) return;
  try {
    const url=new URL(match[0]);
    if(url.protocol!=='https:'&&url.protocol!=='http:') return;
    const ozon=url.hostname==='ozon.ru'||url.hostname.endsWith('.ozon.ru');
    const label=ozon?(/похож|аналог/i.test(value??'')?'Похожий товар на Ozon':'Открыть на Ozon'):'Открыть ссылку';
    return {href:url.href,label};
  } catch {
    return;
  }
}

function ProductPhoto({url,alt,thumbnail=false}:{url?:string;alt:string;thumbnail?:boolean}) {
  const [failed,setFailed]=useState(false);
  return <div className={thumbnail?'archive-photo archive-thumbnail':'archive-photo archive-photo-large'}>
    {url&&!failed?<img src={url} alt={alt} loading={thumbnail?'lazy':'eager'} decoding="async" onError={()=>setFailed(true)}/>:
      <span>{thumbnail?'—':'Фото отсутствует'}</span>}
  </div>;
}

function PhotoUpload({save}:{save:(photo:string)=>Promise<void>}) {
  const [saving,setSaving]=useState(false);
  const [error,setError]=useState('');
  async function choose(event:ChangeEvent<HTMLInputElement>) {
    const file=event.target.files?.[0];
    event.target.value='';
    if(!file) return;
    setSaving(true);setError('');
    try {await save(await photoJPEG(file));}
    catch(error) {setError(error instanceof Error?error.message:String(error));}
    finally {setSaving(false);}
  }
  return <div className="archive-upload">
    <label className="button secondary">
      {saving?'Загружаем…':'Добавить фото'}
      <input type="file" accept="image/*" disabled={saving} onChange={choose}/>
    </label>
    {error&&<p className="alert" role="alert">{error}</p>}
  </div>;
}

export function ArchiveCatalog({products,company,savePhoto}:{
  products:ArchiveProduct[]; company:number; savePhoto:(sku:string,photo:string)=>Promise<void>;
}) {
  const [filter,setFilter]=useState('');
  const [opened,setOpened]=useState('');
  const [uploaded,setUploaded]=useState<string[]>([]);
  const query=filter.trim().toLocaleLowerCase('ru-RU');
  const matching=products.filter(product=>[product.sku,product.name,product.shop].join(' ').toLocaleLowerCase('ru-RU').includes(query));
  return <>
    <label className="search">Поиск по каталогу
      <input value={filter} onChange={event=>setFilter(event.target.value)} placeholder="Название или артикул"/>
    </label>
    <div className="archive-products">
      {matching.length===0&&<p className="empty" role="status">{query?'Товары не найдены':'Карточек пока нет'}</p>}
      {matching.map(product=>{
        const hasPhoto=product.hasPhoto||uploaded.includes(product.sku);
        const url=hasPhoto?'/api/import-archive/photos/'+encodeURIComponent(product.sku)+'?company='+company:undefined;
        const link=marketplaceLink(product.url);
        const expanded=opened===product.sku;
        const detailID='archive-product-'+encodeURIComponent(product.sku);
        return <article className="archive-product" key={product.sku}>
          <div className="archive-product-bar">
            <button type="button" className="archive-product-trigger" aria-expanded={expanded}
              aria-controls={expanded?detailID:undefined} onClick={()=>setOpened(expanded?'':product.sku)}>
              <ProductPhoto key={url??'empty'} url={url} alt="" thumbnail/>
              <span className="archive-product-title">
                <strong>{product.name}</strong>
                <small className="mono">{product.sku}</small>
              </span>
              <span className="archive-chevron" aria-hidden="true"/>
            </button>
            {link&&<a href={link.href} target="_blank" rel="noopener noreferrer" className="button secondary archive-product-link"
              aria-label={link.label+' · '+product.sku}>{link.label}</a>}
          </div>
          {expanded&&<div className="archive-product-body" id={detailID}>
            <div>
              <ProductPhoto key={url??'empty'} url={url} alt={product.name}/>
              {!hasPhoto&&<PhotoUpload save={async photo=>{
                await savePhoto(product.sku,photo);
                setUploaded(old=>[...old,product.sku]);
              }}/>}
            </div>
            <div className="archive-product-description">
              {product.shop&&<small>{product.shop}</small>}
              <p className="archive-text">{product.description||'Описание отсутствует'}</p>
              {product.notes&&<p className="archive-text archive-product-note">{product.notes}</p>}
              {product.technicalSource&&<small className="archive-text">Источник описания · {product.technicalSource}</small>}
            </div>
          </div>}
        </article>;
      })}
    </div>
  </>;
}

function LotDetails({lot,productNames,freightCny,freightRub}:{
  lot:ArchiveLot; productNames:Map<string,string>; freightCny:number|null; freightRub:number|null;
}) {
  const local=Object.entries(lot.expenseDetails??{}).filter(([,amount])=>amount!==0);
  return <div className="archive-lot-body">
    <div className="table-scroll archive-lot-table">
      <table>
        <caption>Состав партии № {lot.id}</caption>
        <thead><tr>{['Артикул и товар','Количество','Цена за шт., ¥','Сумма, ¥','Вес за шт., кг'].map(title=><th key={title}>{title}</th>)}</tr></thead>
        <tbody>
          {lot.items.map((item,index)=><tr key={item.sku+':'+index}>
            <td><span className="mono">{item.sku}</span>{productNames.has(item.sku)&&<small>{productNames.get(item.sku)}</small>}</td>
            <td>{number.format(item.qty)} шт.</td>
            <td>{precision.format(item.price)}</td>
            <td>{money.format(item.qty*item.price)}</td>
            <td>{precision.format(item.weight)}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
    <div className="archive-lot-costs">
      <section>
        <h3>Товар</h3>
        <p>{lot.goodsRate>0?'Курс товара · '+precision.format(lot.goodsRate)+' ₽/¥':'Курс товара не указан'}</p>
      </section>
      <section>
        <h3>Доставка</h3>
        <dl className="archive-cost-lines">
          {lot.charges.map((amount,index)=>amount!==0&&<div key={index}>
            <dt>{freightLabels[index]??'Доставка'}</dt><dd>{money.format(amount)} ¥</dd>
          </div>)}
          {freightCny!==null&&<div><dt>Курс доставки</dt><dd>{lot.freightRate>0?precision.format(lot.freightRate)+' ₽/¥':'Не указан'}</dd></div>}
          {freightRub!==null&&<div><dt>Доставка по курсу</dt><dd>{money.format(freightRub)} ₽</dd></div>}
          {lot.localExpenses!==undefined&&<div className="archive-local-costs">
            <dt>Отдельные расходы в рублях</dt><dd>{money.format(lot.localExpenses)} ₽</dd>
          </div>}
          {local.map(([code,amount])=><div key={code} className="archive-cost-line-detail">
            <dt>{localLabels[code]??code}</dt><dd>{money.format(amount)} ₽</dd>
          </div>)}
          {freightRub!==null&&lot.localExpenses!==undefined&&lot.localExpenses>0&&
            <div className="archive-cost-total"><dt>Доставка и сборы</dt><dd>{money.format(freightRub+lot.localExpenses)} ₽</dd></div>}
        </dl>
        {freightCny===null&&lot.localExpenses===undefined&&<p>Сумма доставки в юанях не указана.</p>}
      </section>
    </div>
    {(lot.supplier||lot.document||lot.expenseNote||lot.notes)&&
      <details className="archive-lot-notes"><summary>Документы и примечания</summary>
        {lot.supplier&&<p>Поставщик · {lot.supplier}</p>}
        {lot.document&&<p className="archive-text">Документ · {lot.document}</p>}
        {lot.expenseNote&&<p className="archive-text">{lot.expenseNote}</p>}
        {lot.notes&&<p className="archive-text">{lot.notes}</p>}
      </details>}
  </div>;
}

function LotAmount({cny,rub}:{cny:number|null;rub:number|null}) {
  if(cny===null) return <><strong>—</strong><small>Сумма в ¥ не указана</small></>;
  return <><strong>{money.format(cny)} ¥</strong><small>{rub===null?'Курс не указан':money.format(rub)+' ₽'}</small></>;
}

export function ArchiveLots({lots,products}:{lots:ArchiveLot[];products:{sku:string;name:string}[]}) {
  const [opened,setOpened]=useState('');
  const productNames=new Map(products.map(product=>[product.sku,product.name]));
  const sorted=[...lots].sort((a,b)=>b.date.localeCompare(a.date)||Number(b.id)-Number(a.id));
  if(sorted.length===0) return <p className="empty">Партий пока нет.</p>;
  return <div className="archive-lots">
    {sorted.map(lot=>{
      const freightCny=lot.charges.reduce((total,amount)=>total+amount,0)||null;
      const freightRub=freightCny!==null&&lot.freightRate>0?freightCny*lot.freightRate:null;
      const goodsCny=lot.items.reduce((total,item)=>total+item.qty*item.price,0);
      const goodsRub=lot.goodsRate>0?goodsCny*lot.goodsRate:null;
      const quantity=lot.items.reduce((total,item)=>total+item.qty,0);
      const expanded=opened===lot.id;
      const detailID='archive-lot-'+lot.id;
      return <article className="archive-lot" key={lot.id}>
        <button type="button" className="archive-lot-trigger" aria-expanded={expanded}
          aria-controls={expanded?detailID:undefined} onClick={()=>setOpened(expanded?'':lot.id)}>
          <span><small>Партия № {lot.id}</small><strong>{lot.date?lot.date.split('-').reverse().join('.'):'Дата не указана'}</strong></span>
          <span><small>Состав</small><strong>{number.format(quantity)} шт.</strong><small>Позиций · {number.format(lot.items.length)}</small></span>
          <span><small>Товар</small><LotAmount cny={goodsCny} rub={goodsRub}/></span>
          <span><small>Доставка</small><LotAmount cny={freightCny} rub={freightRub}/>
            {lot.notes?.includes('значение сохранено для проверки')&&<small className="archive-review-note">Рублёвые расходы требуют сверки</small>}
          </span>
          <span className="archive-chevron" aria-hidden="true"/>
        </button>
        {expanded&&<div id={detailID}>
          <LotDetails lot={lot} productNames={productNames} freightCny={freightCny} freightRub={freightRub}/>
        </div>}
      </article>;
    })}
  </div>;
}

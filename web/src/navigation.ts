export const screens = ['Остатки','Товары','Экземпляры','Приёмка','Перемещение','Списание','Этикетки','Поставки','Архив импорта','Настройки'] as const;
export type Screen = typeof screens[number];
export const adminScreens: Screen[] = ['Поставки','Архив импорта'];

const screenPaths:Record<Screen,string> = {
  'Остатки':'balances','Товары':'products','Экземпляры':'units','Приёмка':'receiving','Перемещение':'moves',
  'Списание':'writeoffs','Этикетки':'labels','Поставки':'shipments','Архив импорта':'import-archive','Настройки':'settings',
};

export const importArchiveSections = [
  {id:'catalog',label:'Карточки товаров'},
  {id:'lots',label:'Партии и расходы'},
  {id:'sales',label:'Продажи и возвраты'},
  {id:'fees',label:'Комиссии и начисления'},
] as const;
export type ArchiveSection = typeof importArchiveSections[number]['id'];

type Subpage = {id:string; label:string; access?:'admin'|'catalog_admin'|'system'|'company'};
const subpages:Partial<Record<Screen,readonly Subpage[]>> = {
  'Поставки': [
    {id:'register',label:'Реестр поставок'},
    {id:'create',label:'Новая поставка'},
    {id:'payments',label:'Оплата поставок'},
  ],
  'Товары': [
    {id:'catalog',label:'Каталог'},
    {id:'create',label:'Новый товар',access:'catalog_admin'},
    {id:'categories',label:'Категории',access:'catalog_admin'},
    {id:'stores',label:'Магазины'},
  ],
  'Экземпляры': [{id:'register',label:'Реестр'},{id:'scan',label:'Поиск по коду'}],
  'Приёмка': [{id:'shipments',label:'Поставки'},{id:'initial',label:'Первичная приёмка',access:'admin'}],
  'Перемещение': [{id:'create',label:'Новое перемещение'},{id:'history',label:'История перемещений'}],
  'Этикетки': [{id:'prepare',label:'Подготовить к печати'},{id:'history',label:'История печати'}],
  'Архив импорта': importArchiveSections,
  'Настройки': [
    {id:'warehouses',label:'Склады',access:'company'},
    {id:'users',label:'Пользователи и доступ',access:'admin'},
    {id:'documents',label:'Документы',access:'company'},
    {id:'audit',label:'Аудит',access:'admin'},
    {id:'companies',label:'Юрлица',access:'system'},
  ],
};

export type PageView = {company:number; screen:Screen; tab:string; shipment:number; unit:number};
export const defaultView:PageView = {company:0,screen:'Остатки',tab:'',shipment:0,unit:0};
const shipmentScreens:Screen[] = ['Приёмка','Поставки','Этикетки'];

type Access = {company:number; admin:boolean; catalogAdmin:boolean; system:boolean};
export function pagesFor(screen:Screen,{company,admin,catalogAdmin,system}:Access) {
  return (subpages[screen]??[]).filter(page=>{
    switch(page.access) {
      case 'admin':return admin;
      case 'catalog_admin':return catalogAdmin;
      case 'system':return system;
      case 'company':return company>0;
      default:return true;
    }
  });
}

export function resolvePage(view:PageView,access:Access):PageView {
  const {company,admin}=access;
  const screen=!company||(adminScreens.includes(view.screen)&&!admin)?'Настройки':view.screen;
  const sameView=screen===view.screen&&(view.company===0||view.company===company);
  const pages=pagesFor(screen,access);
  const tab=pages.find(page=>sameView&&page.id===view.tab)?.id??pages[0]?.id??'';
  return {
    company,screen,tab,
    shipment:sameView&&shipmentScreens.includes(screen)&&!(screen==='Поставки'&&tab==='create')&&
      !(screen==='Приёмка'&&tab==='initial')?view.shipment:0,
    unit:sameView&&screen==='Экземпляры'?view.unit:0,
  };
}

export function readPageView():PageView {
  const params=new URLSearchParams(window.location.search);
  const screen=screens.find(item=>screenPaths[item]===params.get('section'))??defaultView.screen;
  function id(name:string) {
    const raw=params.get(name);
    const number=Number(raw);
    return raw&&/^\d+$/.test(raw)&&Number.isSafeInteger(number)&&number>0?number:0;
  }
  return {
    company:id('company'),screen,
    tab:params.get('tab')??(screen==='Архив импорта'?params.get('archive')??'':''),
    shipment:id('shipment'),unit:id('unit'),
  };
}

export function pageURL(view:PageView) {
  const url=new URL(window.location.href);
  const params=url.searchParams;
  if(view.company) params.set('company',String(view.company));
  else params.delete('company');
  if(view.company||view.screen!==defaultView.screen) params.set('section',screenPaths[view.screen]);
  else params.delete('section');
  if(view.tab) params.set('tab',view.tab);
  else params.delete('tab');
  if(view.shipment) params.set('shipment',String(view.shipment));
  else params.delete('shipment');
  if(view.unit) params.set('unit',String(view.unit));
  else params.delete('unit');
  params.delete('archive');
  return url;
}

export function writePageView(view:PageView,replace=false) {
  const url=pageURL(view);
  if(url.href===window.location.href) return;
  if(replace) window.history.replaceState(null,'',url);
  else window.history.pushState(null,'',url);
}

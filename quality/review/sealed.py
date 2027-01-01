"""Independent pre-frozen adversarial cases. No URLs are ever requested.

Tests classify the *offered* field, never an address, office, unit, related
listing, example, advertisement or separate line item on the same page. Sparse
positive cases exercise common data and additional challenging valid inputs.
Synthetic phrases and generated identities contain no saved portal data.
"""
import json
from pathlib import Path
import re
import sys
from collections import Counter, defaultdict
from copy import deepcopy
from lxml import etree

SCRAPER=Path(__file__).resolve().parents[2]/'neofyis-geopulse'/'scraper'
sys.path.insert(0,str(SCRAPER))
import commercial_detail as cd
import location_evidence as le
import listing_fields as lf

SERIAL='2m'+'7'*15
OTHER='2m'+'6'*15
URL='https://www.imot.bg/obiava-'+SERIAL+'-dava-pod-naem-magazin-grad-sofiya-tsentar'
REF={'@type':'Offer','price':1230,'priceCurrency':'EUR','url':URL,
     'itemOffered':{'@type':'Product','sku':SERIAL}}
results=defaultdict(Counter)
failures=[]


def check(family,name,got,expected):
    if expected is None:
        score='TN' if got is None else 'FP'
    elif got is None:
        score='FN'
    elif got==expected and type(got) is type(expected):
        score='TP'
    else:
        score='wrong'
    results[family][score]+=1
    if score in ('FN','FP','wrong'):
        failures.append((family,name,score))


def panel(*,floor='Партер от 6',vat='Не се начислява ДДС',body='',strong_tail='',
          strong_before='',canonical=URL,code=SERIAL,offer=None,duplicate_offer=False,
          wrapper='',extra='',more_params='',price='1 230 €',area='106 m<sup>2</sup>',
          district='Център',title_place='Център',caption='Дава под Наем МАГАЗИН',period=''):
    entities=deepcopy(REF if offer is None else offer)
    if duplicate_offer: entities=[entities,deepcopy(entities)]
    tag='<div>Етаж:<br>'+strong_before+'<strong>'+floor+'</strong>'+strong_tail+'</div>' if floor else ''
    note='<div>'+vat+'</div>' if vat else ''
    location='<div class="advHeader"><div class="info"><div class="location">град София, '+district+'</div></div></div>'
    params='<div class="adParams"><div>Площ:<br><strong>'+area+'</strong></div>'+tag+more_params+'</div>'
    if wrapper: params=f'<div class="{wrapper}">'+params+'</div>'
    return (
        f'<html><head><link rel="canonical" href="{canonical}"><script type="application/ld+json">{json.dumps(entities)}</script></head>'
        f'<body><div class="ad2023"><div class="left">{location}'
        f'<div class="adPrice"><div class="price"><div class="cena">{price}</div>{period}{note}</div></div>{params}'
        f'<div class="moreInfo"><div class="text">{body}</div></div></div>'
        f'<div class="right"><div class="sticky"><div class="contactsBox">'
        f'<div class="obTitle"><h1>{caption}<div>град София, {title_place}</div><span>Обява: {code}</span></h1></div>'
        f'</div></div></div>{extra}</div></body></html>')


def detail(**kw):
    html=panel(**kw)
    tree=etree.HTML(html.encode(),parser=etree.HTMLParser(encoding='UTF-8',no_network=True))
    return cd.commercial_detail(tree,URL)


def value(data,field):
    record=(data or {}).get(field)
    if not record: return None
    if isinstance(record,dict): return record.get('value')
    return record


def floors():
    positives=[
        ('партер',0),('  ПАРТЕР  от\u00a08 ',0),('Партерен етаж',0),
        ('Сутерен от 4',-1),('Мазе',-1),('1-ви от 4',1),('2-ри етаж от 5',2),
        ('9-ти',9),('3 от 3',3),('-2',-2),('0',0),('Ground floor of 3',0),
        ('Basement',-1),('4 of 7',4),('3-ти ет.',3)]
    negatives=['над партер','полу-сутерен','мецанин','междинен','технически',
               'Партер + галерия','сутерен и партер','2-ри и 3-ти','2-4','07/09',
               'две нива','-1 / 0','1, 2','2 от 1','3 от 2.5','2.1','2 от 0',
               'последен от 6','0 м','+1 стъпало','ground floor access','not ground floor',
               'вход партер','1.10.2020','5°','2026','2A','кота 0',True,None,1,{},'']
    for i,(text,want) in enumerate(positives): check('floor',f'positive-{i}',lf.floor_value(text),want)
    for i,text in enumerate(negatives): check('floor',f'negative-{i}',lf.floor_value(text),None)


def clauses():
    # A description is scored on the statement it supports in isolation and
    # then, separately, in a real-shaped detail envelope with no labels.
    for field,cases in {
        'floor':[
            ('plain','Етаж: 8',8),
            ('located','Обектът се намира на 4-ти етаж.',4),
            ('located-ground','Заведението е на партер.',0),
            ('located-basement','Складът е в сутерен.',-1),
            ('upper','    МАГАЗИНЪТ Е НА ПАРТЕР!  ',0),
            ('ordinal','Етаж: 2-ри етаж',2),
            ('label-period','Етаж: 4.',4),
            ('other-subject','Магазин със склад. Банката е на партер.',None),
            ('conditional','Ако магазинът е на партер, наемът ще бъде друг.',None),
            ('units','Номер на обект: 2. Площ: 93 кв.м',None),
            ('spatial','Обектът е на 2 км от Центъра.',None),
            ('entrance','Входът е на партер. Офисът е над него.',None),
            ('alternative','Магазинът е на партер или на първи етаж.',None),
            ('scope-office','Управление на агенцията. Офисът е на партер.',None),
            ('scope-second','Предлагаме и съседен магазин. Магазинът е на партер.',None),
            ('scope-agent','Адрес за огледи и ключове:\nЕтаж: 5',None),
            ('negative','Магазинът не е на партер.',None),
            ('negated-label','Етаж: -',None),
            ('levels','Магазинът е на партер. Има второ ниво за търговия.',None),
            ('two-levels','Магазинът е на партер. Втори етаж също е включен.',None),
            ('old','Преди преустройството: Магазинът е на партер.',None),
        ],
        'vat':[
            ('plain','Обявената цена е без ДДС.', 'excluded'),
            ('explicit','Наемът е с включен ДДС!', 'included'),
            ('not-charged','Върху цената не се начислява ДДС.', 'not_charged'),
            ('quoted','Наемната цена е без включен ДДС.', 'excluded'),
            ('upper','МЕСЕЧНИЯТ НАЕМ Е С ДДС.', 'included'),
            ('fee','Само таксата за услуги е с включен ДДС.',None),
            ('conditional','При наем над година цената е без ДДС.',None),
            ('negated','Цената не е с ДДС.',None),
            ('parking','Наем за паркомясто. Цената е с ДДС.',None),
            ('deposit','Изисква се депозит. Сумата е без ДДС.',None),
            ('agent','Комисиона за посредничество:\nЦена без ДДС.',None),
            ('contact','Допълнителен офис под наем. Наемът е с ДДС.',None),
            ('example','Примерна оферта:\nЦената е с ДДС.',None),
            ('multiple','Цената е с или без ДДС в зависимост от срока.',None),
            ('terms-net','Крайна цена за наемателя.',None),
            ('bare','ДДС',None),
            ('revoked','Стара информация! Цената е без ДДС. Вече не важи.',None),
        ],
    }.items():
        for name,text,want in cases:
            levels,terms,ambiguous=cd.text_signals(text)
            values=levels if field=='floor' else terms
            out=next(iter(values)) if len(values)==1 and not (field=='floor' and ambiguous) else None
            check('signal-'+field,name,out,want)
            rendered=value(detail(floor=None,vat=None,body=text),field)
            check('paragraph-'+field,name,rendered,want)


def structured():
    for name,options in [
        ('key',dict(code=OTHER)),('sku',dict(offer={**REF,'itemOffered':{'@type':'Product','sku':OTHER}})),
        ('canonical',dict(canonical=URL+'-ul-shest')),('other-ad',dict(offer={**REF,'url':URL+'x'})),
        ('caption',dict(caption='Продава МАГАЗИН')),('type',dict(caption='Дава под Наем ОФИС')),
        ('co-mingled',dict(duplicate_offer=True)),('no-price',dict(price='Цена при запитване')),
        ('foreign',dict(offer={**REF,'priceCurrency':'BGN'})),('mismatch',dict(price='1 231 €')),
        ('alternate-unit',dict(period='<span>/ден</span>')),('range',dict(area='106 – 120 m2')),
        ('wrong-place',dict(title_place='Младост 4')),('extra-district',dict(district='Център, Изток')),
        ('agency-panel',dict(wrapper='dealer')),('related-panel',dict(wrapper='relatedListings')),
        ('multiple-areas',dict(more_params='<div>Площ:<strong>90 m2</strong></div>')),
        ('conflicting-ids',dict(offer={**REF,'itemOffered':{**REF['itemOffered'],'url':URL+'-other'}})),
        ('organization',dict(offer={**REF,'itemOffered':{'@type':'Organization','sku':SERIAL}})),
        ('invalid-label',dict(offer={**REF,'price':-1230})),
    ]:
        result=detail(**options)
        check('identity',name,None if result is None else True,None)
    check('identity','valid',detail() is not None,True)
    check('identity','valid-no-terms',detail(floor=None,vat=None) is not None,True)
    # A single matching strong value with a continuation is not the whole field.
    for field,items in {
        'floor':[
            ('ground',{},0),('basement',dict(floor='Сутерен'),-1),
            ('ordinary',dict(floor='2-ри от 7'),2),
            ('absent',dict(floor=None),None),('conflicting',dict(body='Магазинът е на 3-ти етаж.'),None),
            ('two-values',dict(more_params='<div>Етаж: <strong>4-ти</strong></div>'),None),
            ('two-levels',dict(strong_tail=' и второ ниво'),None),
            ('two-levels-span',dict(floor='1-ви',strong_tail='<span>, 2-ри</span>'),None),
            ('range',dict(floor='2',strong_before='1 - '),None),
            ('unsupported',dict(floor='надпартерен',body='Обектът е на партер.'),None),
            ('misleading',dict(floor=None,body='<script>Етаж: 5</script>'),None),
            ('invisible',dict(floor=None,body='<div hidden>Етаж: 8</div>'),None),
            ('office-person',dict(floor=None,body='За контакт с агента:<br/>Офисът е на партер.'),None),
        ],
        'vat':[
            ('not-charged',{},'not_charged'),('included',dict(vat='Цената е с ДДС'),'included'),
            ('excluded',dict(vat='Цената е без ДДС'),'excluded'),
            ('commission',dict(vat='Комисиона без ДДС'),None),
            ('conflict',dict(vat='Цената е с ДДС',body='Наемът е без ДДС.'),None),
            ('two-statements',dict(vat=None,body='Наемът е с ДДС. Цената е без ДДС.'),None),
            ('duplicate-unrelated',dict(vat=None,extra='<div class="adPrice"><div class="price"><div>Цената е с ДДС</div></div></div>'),None),
            ('hidden-fee',dict(vat=None,body='<div style="display:none">Наемът е с ДДС.</div>'),None),
            ('inline',dict(vat='Цената е <b>с</b> ДДС'),'included'),
            ('taxable-extra',dict(vat='Цената е без ДДС за второ помещение'),None),
        ],
    }.items():
        for name,options,want in items:
            check('panel-'+field,name,value(detail(**options),field),want)


def address():
    street='ул. „Бледа мъгла“'
    named=f'{street} №83Б'
    pos=[
        ('label','Адрес на магазина: '+named),
        ('object','Адрес на обекта: '+street+' 83Б.'),
        ('room','Адрес на помещението: '+street+' номер 83Б.'),
        ('property','Адрес на имота: '+street+' Nº 83Б'),
    ]
    neg=[
        ('entrance-instructions','Входът е откъм '+named),
        ('across','През улицата от '+named),
        ('corner','Имотът е на ъгъла до кръстовището при '+named),
        ('office','Наш адрес за срещи:<br/>'+named),
        ('nearby','Между '+named+' и главния път'),
        ('showroom','Мостри могат да се видят на '+named),
        ('historical','Предишен адрес на имота: '+named),
        ('customer','Офис за обслужване на клиенти: '+named),
        ('contact-with-separator','Запишете час за консултация; '+named),
        ('dealer-different-line','Адрес на агента:\n'+named),
        ('shade','Сградата закрива гледката към '+named),
        ('transport','Автобусна спирка на '+named),
        ('different-unit','Втора възможност на '+named),
        ('explicit-range','Адрес на имота: '+street+' №83, 85'),
        ('number-unit','Адрес на магазина: '+street+' №83 м²'),
        ('conditional','Ако предпочитате центъра, вижте и адрес на обекта: '+named),
        ('abandoned','Откажете адрес на имота: '+named),
        ('no-location','Адрес на имота: район Център, блок 83'),
        ('landmark-id','Пътят граничи с обект с идентификатор: 68134.'+'.'.join(['9','9','3'])),
        ('id-malformed','Идентификатор: 68134.'+'.'.join(['9','9','3'])+'х'),
        ('id-short','Идентификатор: 68134.'+'.'.join(['9','9'])),
        ('id-slash','Идентификатор: 68134.'+'.'.join(['9','9','3'])+'/7'),
    ]
    for name,body in pos+neg:
        info=le.evidence(panel(body=body),URL)
        fields=[k for k in ('point','address','unit','building') if k in info]
        got=None if not fields else (True if fields==['address'] and re.search(r'83б\.?$',str(info['address']).casefold()) else False)
        check('address',name,got,True if (name,body) in pos else None)
    for name,opts in [
        ('wrong-canonical',dict(canonical=URL+'-ul-new')),
        ('wrong-title',dict(code=OTHER)),
        ('wrong-product',dict(offer={**REF,'itemOffered':{'@type':'Product','sku':OTHER}})),
    ]:
        info=le.evidence(panel(body=pos[0][1],**opts),URL)
        got=True if any(k in info for k in ('point','address','unit','building')) else None
        check('address',name,got,None)


if __name__=='__main__':
    floors()
    clauses()
    structured()
    address()
    for family,counts in sorted(results.items()):
        print(family,sum(counts.values()),dict(counts))
    print('Checks',sum(sum(c.values()) for c in results.values()))
    print('Failures',len(failures))
    for failure in failures:
        print(' '.join(failure))

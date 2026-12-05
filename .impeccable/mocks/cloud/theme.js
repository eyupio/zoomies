(function(){var q=new URLSearchParams(location.search).get('theme');var d=q?q==='dark':false;
var r=document.documentElement;function set(x){r.dataset.theme=x?'dark':'light'}set(d);
document.addEventListener('click',function(e){if(e.target.closest('#themer')){d=!d;set(d)}});})();

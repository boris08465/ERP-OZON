export async function photoJPEG(file:File) {
  if(file.size>20*1024*1024) throw new Error('Выберите фото размером до 20 МБ');
  const picture=await createImageBitmap(file).catch(()=>{throw new Error('Не удалось открыть изображение');});
  try {
    const scale=Math.min(1,1000/Math.max(picture.width,picture.height));
    const canvas=document.createElement('canvas');
    canvas.width=Math.max(1,Math.round(picture.width*scale));
    canvas.height=Math.max(1,Math.round(picture.height*scale));
    const context=canvas.getContext('2d');
    if(!context) throw new Error('Не удалось обработать фото');
    context.fillStyle='#fff';
    context.fillRect(0,0,canvas.width,canvas.height);
    context.drawImage(picture,0,0,canvas.width,canvas.height);
    const encoded=canvas.toDataURL('image/jpeg',.84).split(',')[1];
    return encoded.length<=Math.floor((700*1024)/3)*4
      ?encoded:canvas.toDataURL('image/jpeg',.65).split(',')[1];
  } finally {
    picture.close();
  }
}

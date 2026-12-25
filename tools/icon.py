from PIL import Image,ImageDraw
S=1024;k=S/64
im=Image.new('RGBA',(S,S),(0,0,0,0));d=ImageDraw.Draw(im)
b=lambda *a:[v*k for v in a]
d.rounded_rectangle(b(3,6,61,62),14*k,fill=(158,158,166,255))
g=Image.new('RGBA',(S,S));gd=ImageDraw.Draw(g)
for y in range(S):
    v=int(255-34*y/S);gd.line([(0,y),(S,y)],fill=(v,v,min(255,v+3),255))
m=Image.new('L',(S,S),0);ImageDraw.Draw(m).rounded_rectangle(b(3,2,61,56),14*k,fill=255)
im.paste(g,(0,0),m)
def line(p,w):
    d.line([(x*k,y*k) for x,y in p],fill=(13,13,15,255),width=int(w*k),joint='curve')
    for x,y in p:d.ellipse(b(x-w/2,y-w/2,x+w/2,y+w/2),fill=(13,13,15,255))
line([(18,16),(18,42)],5.2);line([(36,16),(20,30),(36,42)],5.2);line([(47,14),(47,44)],3.4)
im.resize((256,256),Image.LANCZOS).save('tools/klavly.ico',sizes=[(n,n) for n in(256,128,64,48,40,32,24,20,16)])
im.resize((128,128),Image.LANCZOS).save('ui/icon.png')

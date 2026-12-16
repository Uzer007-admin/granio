#version 110

attribute vec2 vert;
#ifdef GRANIO_INSTANCED
attribute vec4 vertRect;
attribute vec4 vertTexCoord;
#else
attribute vec2 vertTexCoord;
#endif
attribute vec4 vertColor;

varying vec2 fragTexCoord;
varying vec4 fragColor;

void main() {
#ifdef GRANIO_INSTANCED
    fragTexCoord = mix(vertTexCoord.xy, vertTexCoord.zw, vert);
    gl_Position = vec4(mix(vertRect.xy, vertRect.zw, vert), 0, 1);
#else
    fragTexCoord = vertTexCoord;
    gl_Position = vec4(vert, 0, 1);
#endif
    fragColor = vertColor;
}

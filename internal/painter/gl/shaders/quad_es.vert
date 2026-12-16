#version 100

#ifdef GL_FRAGMENT_PRECISION_HIGH
precision highp float;
#else
precision mediump float;
#endif

attribute vec2 vert;
uniform vec4 clipBounds;
uniform vec4 inset;
varying vec2 fragTexCoord;

void main() {
    gl_Position = vec4(mix(clipBounds.xy, clipBounds.zw, vert), 0.0, 1.0);
    fragTexCoord = mix(inset.xy, inset.zw, vert);
}

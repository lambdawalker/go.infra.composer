// The native progress element owns the value and accessible label.
document.querySelectorAll("canvas.progress-shader").forEach(canvas => {
  const meter = canvas.previousElementSibling;
  const motion = matchMedia("(prefers-reduced-motion: no-preference)");
  const gl = canvas.getContext("webgl", {alpha:true, antialias:false, depth:false});
  if (!gl) return;

  const program = gl.createProgram();
  function attach(type, source) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    gl.attachShader(program, shader);
    gl.deleteShader(shader);
  }
  attach(gl.VERTEX_SHADER, `
    attribute vec2 position;
    void main() { gl_Position = vec4(position, 0., 1.); }
  `);
  attach(gl.FRAGMENT_SHADER, `
    precision highp float;
    uniform vec2 size;
    uniform float progress, time;
    void main() {
      // Two rows of triangles, with an aspect ratio independent of card width.
      vec2 grid = gl_FragCoord.xy * 2.0 / size.y;
      grid.x = grid.x * 0.8660254 - grid.y * 0.5;
      vec2 cell = floor(grid);
      vec2 local = fract(grid);
      float upper = step(1.0, local.x + local.y);
      vec2 bary = mix(local, 1.0 - local, upper);
      float edge = min(min(bary.x, bary.y), 1.0 - bary.x - bary.y);
      float seed = fract(sin(dot(cell, vec2(12.9898, 78.233)) + upper * 7.0) * 43758.5453);
      float center = (cell.x + cell.y * 0.5 + 0.5 + upper * 0.5) * size.y / 1.7320508;
      float tile = size.y / size.x;
      float start = clamp(center / size.x + (seed - 0.5) * tile * 0.5, 0.0, 1.0 - tile);
      float fill = smoothstep(start, start + tile, progress);
      if (progress < 0.0) {
        float band = fract(time * 0.32) * 1.5 - 0.25;
        fill = 1.0 - smoothstep(0.07, 0.20, abs(start - band));
      }
      float wave = 0.65 + 0.35 * sin(center / size.y - time * 4.0 + seed);
      float front = exp(-abs(progress - start) / tile) * fill;
      vec3 filledColor = vec3(0.937, 0.435, 0.0);
      vec3 remainingColor = vec3(0.0);
      vec3 color = mix(remainingColor, filledColor, fill);
      float border = 1.0 - smoothstep(0.015, 0.06, edge);
      color = mix(color, vec3(1.0), 0.12 * border);
      float alpha = mix(0.10 + 0.04 * seed, min(1.0, wave + front * 0.3), fill);
      gl_FragColor = vec4(color * alpha, alpha);
    }
  `);
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return;
  gl.useProgram(program);
  const buffer = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1,-1, 3,-1, -1,3]), gl.STATIC_DRAW);
  const position = gl.getAttribLocation(program, "position");
  gl.enableVertexAttribArray(position);
  gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0);
  const size = gl.getUniformLocation(program, "size");
  const progress = gl.getUniformLocation(program, "progress");
  const time = gl.getUniformLocation(program, "time");
  let visible = false, frame = 0;
  function draw(now) {
    const scale = Math.min(devicePixelRatio, 2);
    const width = Math.round(canvas.clientWidth * scale);
    const height = Math.round(canvas.clientHeight * scale);
    if (width && height) {
      if (canvas.width !== width || canvas.height !== height) {
        canvas.width = width;
        canvas.height = height;
        gl.viewport(0, 0, width, height);
      }
      gl.uniform2f(size, width, height);
      gl.uniform1f(progress, meter.position);
      gl.uniform1f(time, (now / 1000) % (Math.PI * 500));
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }
    frame = requestAnimationFrame(draw);
  }
  function schedule() {
    cancelAnimationFrame(frame);
    if (visible && motion.matches && !document.hidden && !gl.isContextLost()) frame = requestAnimationFrame(draw);
  }
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    schedule();
  }).observe(canvas);
  motion.addEventListener("change", schedule);
  document.addEventListener("visibilitychange", schedule);
  canvas.addEventListener("webglcontextlost", () => {
    meter.classList.remove("shader-ready");
    cancelAnimationFrame(frame);
  });
  meter.classList.add("shader-ready");
});

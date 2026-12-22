'use client';

import { useEffect, useRef, useState } from 'react';
import { MoveHorizontal, RotateCcw, RotateCw, Scan } from 'lucide-react';
import type { renderStack } from './stackScene';

type Props = {
  layer: number | null;
  onSelect: (layer: number | null) => void;
};

export default function ServerStack({ layer, onSelect }: Props) {
  const ref = useRef<HTMLCanvasElement>(null);
  const scene = useRef<ReturnType<typeof renderStack> | null>(null);
  const [ready, setReady] = useState(false);

  useEffect(() => {
    const canvas = ref.current!;
    const reduced = matchMedia('(prefers-reduced-motion: reduce)');
    let active = true;
    function showStill() {
      canvas.hidden = true;
      scene.current?.dispose();
      scene.current = null;
      setReady(false);
    }
    async function update() {
      if (reduced.matches) {
        showStill();
        return;
      }
      try {
        const { renderStack } = await import('./stackScene');
        if (!active || reduced.matches || scene.current) return;
        canvas.hidden = false;
        scene.current = renderStack(canvas, onSelect);
        setReady(true);
      } catch {
        showStill();
      }
    }
    canvas.addEventListener('webglcontextlost', showStill);
    canvas.addEventListener('webglcontextrestored', update);
    update();
    reduced.addEventListener('change', update);
    return () => {
      active = false;
      canvas.removeEventListener('webglcontextlost', showStill);
      canvas.removeEventListener('webglcontextrestored', update);
      reduced.removeEventListener('change', update);
      scene.current?.dispose();
      scene.current = null;
    };
  }, [onSelect]);

  useEffect(() => {
    if (ready) scene.current?.setLayer(layer);
  }, [layer, ready]);

  function reset() {
    scene.current?.reset();
    onSelect(null);
  }

  return (
    <>
      <div className="stack">
        <canvas ref={ref} hidden aria-hidden="true" />
      </div>
      <div className="model-tools" role="group" aria-label="Model controls">
        {ready ? (
          <>
            <span><MoveHorizontal size={15} /> Drag to rotate</span>
            <button aria-label="Rotate left" title="Rotate left" onClick={() => scene.current?.rotate(-Math.PI / 4)}><RotateCcw size={16} /></button>
            <button aria-label="Rotate right" title="Rotate right" onClick={() => scene.current?.rotate(Math.PI / 4)}><RotateCw size={16} /></button>
            <button aria-label="Reset model and demo" title="Reset view" onClick={reset}><Scan size={16} /></button>
          </>
        ) : <span>Choose a layer to explore</span>}
      </div>
    </>
  );
}

import { memo } from 'react'

// Project an original terraced river valley onto a 2:1 isometric grid.
const leaf = ['#8bd26a', '#499f63', '#2e7551']
const shade = ['#6eba65', '#37855d', '#256152']
const bark = ['#ae825a', '#885c40', '#593d36']
const water = ['#55d3dc', '#2aaaba', '#248da9']
const white = ['#fffcf1', '#f4ede1', '#d5d8cd']
const roof = ['#ffad62', '#dc7544', '#b74832']
function Block({
  x,
  y,
  z,
  h,
  w = 1,
  d = 1,
  c,
}: {
  x: number
  y: number
  z: number
  h: number
  w?: number
  d?: number
  c: string[]
}) {
  const a = 16 * w,
    b = 16 * d,
    t = h * 16
  return (
    <g
      transform={`translate(${(x - y) * 16} ${(x + y) * 8 - z * 16})`}
      strokeWidth=".52"
      strokeLinejoin="round"
    >
      <path d={`M0 0 l${a} ${a / 2} -${b} ${b / 2} -${a} -${a / 2}Z`} fill={c[0]} stroke={c[0]} />
      <path d={`M${-b} ${b / 2} l${a} ${a / 2} v${t} l-${a} -${a / 2}Z`} fill={c[1]} stroke={c[1]} />
      <path d={`M${a} ${a / 2} l-${b} ${b / 2} v${t} l${b} -${b / 2}Z`} fill={c[2]} stroke={c[2]} />
    </g>
  )
}
function Fir({ x, y, z, s = 1 }: { x: number; y: number; z: number; s?: number }) {
  return (
    <g transform={`translate(${(x - y) * 16} ${(x + y) * 8 - z * 16}) scale(${s})`}>
      <Block x={-0.2} y={-0.2} z={2} w={0.4} d={0.4} h={2} c={bark} />
      {[1.9, 1.5, 1].map((w, i) => (
        <Block
          key={w}
          x={-w / 2}
          y={-w / 2}
          w={w}
          d={w}
          z={2 + i * 0.86}
          h={1.06}
          c={i === 0 ? shade : leaf}
        />
      ))}
    </g>
  )
}
function Cabin() {
  return (
    <g transform="translate(55 29)">
      <Block x={0} y={0} z={2} w={3.5} d={3.1} h={2} c={white} />
      <Block x={1.2} y={3.11} z={1.52} w={0.87} d={0.08} h={1.5} c={bark} />
      {[0.4, 1.8].map((y) => (
        <Block
          key={y}
          x={3.52}
          y={y}
          z={1.42}
          w={0.04}
          d={0.76}
          h={0.9}
          c={['#ffc164', '#ce824f', '#7baeab']}
        />
      ))}
      {[0, 1, 2, 3].map((i) => (
        <Block
          key={i}
          x={-0.32 + i * 0.5}
          y={-0.3}
          z={2.23 + i * 0.46}
          w={4.12 - i}
          d={3.72}
          h={0.52}
          c={roof}
        />
      ))}
      <Block x={2.42} y={0.35} z={4.02} w={0.6} d={0.65} h={1.92} c={bark} />
    </g>
  )
}
export const Landscape = memo(function Landscape({
  className,
  viewBox = '0 0 600 300',
  preserveAspectRatio,
}: {
  className?: string
  viewBox?: string
  preserveAspectRatio?: string
} = {}) {
  const cells = []
  for (let y = 0; y < 13; y++)
    for (let x = 0; x < 19; x++) {
      const n = (x * 73 + y * 29 + x * y * 7) % 17
      const river = Math.abs(6 + Math.round(1.45 * Math.sin(y / 2)) - x) <= 1
      const z = river
        ? 0
        : x < 6
          ? Math.max(1, Math.floor(5 - y * 0.51 - x * 0.12))
          : Math.max(1, Math.floor(4 - y * 0.27 + x * 0.03))
      const grass = [
        ['#aadf7e', '#73b96c', '#4f9060'],
        ['#b2df7d', '#87c571', '#619855'],
        ['#9cd672', '#77ad64', '#43835c'],
      ][n % 3]
      cells.push(
        <g key={`${x}-${y}`}>
          <Block x={x} y={y} z={z} h={z + 3} c={river ? water : grass} />
          {river && n < 6 && <Block x={x + 0.2} y={y + 0.3} z={0.03} w={0.55} d={0.07} h={0.02} c={white} />}
          {!river && n === 3 && (
            <Block x={x + 0.25} y={y + 0.2} z={z + 0.27} w={0.28} d={0.28} h={0.27} c={roof} />
          )}
        </g>,
      )
    }
  return (
    <svg
      viewBox={viewBox}
      preserveAspectRatio={preserveAspectRatio}
      aria-hidden
      className={
        className ??
        'absolute right-0 bottom-0 h-auto w-full max-w-[60rem] sm:h-full sm:w-auto dark:brightness-75 dark:hue-rotate-[22deg]'
      }
    >
      <g fill="white" opacity=".78">
        <path d="M48 82h52V66h64v16h38v12H48zM249 32h24V21h50v11h45v12H249zM491 65h29V53h45v12h24v10h-98z" />
        <rect x="420" y="36" width="36" height="36" fill="#fff9c5" />
      </g>
      <path
        d="M0 162h85v-25h44v-18h35V95h29v23h32v12h16v21h40v-29h63v22h65v-29h35v-8h20V91h34V75h29v23h31v15h40v16h30v138H0z"
        fill="#73bfbe"
        opacity=".42"
      />
      <g transform="translate(323 152)">
        {cells}
        <Fir x={1} y={3} z={3} s={1.6} />
        <Fir x={3} y={3} z={3} />
        <Fir x={2} y={5} z={2} s={1.35} />
        <Fir x={4} y={7} z={1} />
        <Fir x={12} y={1} z={4} s={1.8} />
        <Fir x={15} y={2} z={4} s={1.3} />
        <Fir x={16} y={4} z={3} s={2} />
        <Fir x={9} y={3} z={3} s={1.25} />
        <Cabin />
        <Fir x={13} y={8} z={2} s={1.5} />
        <Fir x={14} y={10} z={1} s={1.1} />
        <Fir x={17} y={7} z={2} s={1.8} />
        <Fir x={16} y={9} z={2} s={1} />
      </g>
    </svg>
  )
})

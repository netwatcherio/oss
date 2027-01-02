<template>
  <div class="network-map-container">
    <div class="controls">
      <button @click="resetView" class="control-btn">Reset view</button>
      <button @click="toggleLayout" class="control-btn">
        {{ layoutMode === 'force' ? 'Hierarchical' : 'Force' }} Layout
      </button>
      <select v-model="colorMode" class="control-select">
        <option value="combined">Combined metrics</option>
        <option value="latency">Latency only</option>
        <option value="packetLoss">Packet loss only</option>
      </select>
    </div>
    <div ref="containerRef" class="network-map"></div>
  </div>
</template>

<script lang="ts">
import { ref, onMounted, watch, onUnmounted } from 'vue';
import * as d3 from 'd3';
import type { MtrResult } from '@/types';

export default {
  name: 'NetworkMap',
  props: {
    mtrResults: {
      type: Array as () => MtrResult[],
      required: true,
    },
  },
  emits: ['node-select'],
  setup(props, { emit }) {
    const containerRef = ref<HTMLElement | null>(null);
    const colorMode = ref<'combined' | 'latency' | 'packetLoss'>('combined');
    const layoutMode = ref<'force' | 'hierarchical'>('hierarchical');
    
    const onNodeClick = (node: any) => {
      emit('node-select', {
        id: node.id,
        hostname: node.hostname,
        ip: node.ip,
        hopNumber: node.hopNumber,
        latency: node.latency,
        packetLoss: node.packetLoss,
      });
    };
    
    let visualization: NetworkVisualization | null = null;

    // console.log(props.mtrResults)

    const resetView = () => {
      visualization?.resetZoom();
    };

    const toggleLayout = () => {
      layoutMode.value = layoutMode.value === 'force' ? 'hierarchical' : 'force';
      if (visualization) {
        visualization.setLayout(layoutMode.value);
      }
    };

    const createVisualization = () => {
      if (!containerRef.value || !props.mtrResults.length) return;
      
      if (visualization) {
        visualization.destroy();
      }
      
      visualization = new NetworkVisualization(
        containerRef.value,
        props.mtrResults,
        colorMode.value,
        layoutMode.value,
        onNodeClick
      );
    };

    onMounted(() => {
      createVisualization();
    });

    onUnmounted(() => {
      visualization?.destroy();
    });

    // Callers pass a freshly mapped array on every parent render, so a
    // deep / identity watch rebuilt the whole force layout on unrelated
    // page updates. Rebuild only when the traces themselves change.
    const traceSignature = () =>
      (props.mtrResults ?? [])
        .map((r: any) => `${r?.stop_timestamp ?? ''}:${r?.report?.hops?.length ?? 0}`)
        .join('|');
    watch([traceSignature, colorMode], () => {
      createVisualization();
    });

    return {
      containerRef,
      colorMode,
      layoutMode,
      resetView,
      toggleLayout,
    };
  },
};

// Separate the D3 logic into a class for better organization
class NetworkVisualization {
  private container: HTMLElement;
  private svg!: d3.Selection<SVGSVGElement, unknown, null, undefined>;
  private g!: d3.Selection<SVGGElement, unknown, null, undefined>;
  private simulation!: d3.Simulation<Node, Link>;
  private zoom!: d3.ZoomBehavior<SVGSVGElement, unknown>;
  private tooltip!: d3.Selection<HTMLDivElement, unknown, null, undefined>;
  private nodes: Node[] = [];
  private links: Link[] = [];
  private width: number;
  private height: number;
  private nodeRadius = 22;
  private margin = { top: 60, right: 20, bottom: 100, left: 20 };
  private onNodeClick?: (node: Node) => void;

  constructor(
    container: HTMLElement,
    mtrResults: MtrResult[],
    private colorMode: 'combined' | 'latency' | 'packetLoss',
    private layoutMode: 'force' | 'hierarchical',
    onNodeClick?: (node: Node) => void
  ) {
    this.container = container;
    this.onNodeClick = onNodeClick;
    this.width = container.clientWidth - this.margin.left - this.margin.right;
    this.height = 600 - this.margin.top - this.margin.bottom;
    
    this.processData(mtrResults);

    // A straight route (one node per hop) doesn't need the full canvas: size
    // the hop layout to the widest hop so a 2-hop path isn't a tall empty box.
    if (this.layoutMode === 'hierarchical') {
      const perHop = d3.rollup(this.nodes, v => v.length, d => d.hopNumber);
      const widest = Math.max(1, ...perHop.values());
      this.height = Math.min(this.height, Math.max(160, widest * 90));
    }
    container.style.height = `${this.height + this.margin.top + this.margin.bottom}px`;

    this.initializeSVG();
    this.createVisualization();
  }

  private processData(mtrResults: MtrResult[]) {
    const nodeMap = new Map<string, Node>();
    const linkMap = new Map<string, Link>();

    mtrResults.forEach((result, pathIndex) => {
      // Guard: skip results with missing or malformed data
      if (!result?.report?.hops) return;
      
      let prevNode: Node | null = null;

      result.report.hops.forEach((hop, hopIndex) => {
        const hopNum = hopIndex + 1;
        let nodeId: string;
        let hostname: string | undefined;
        let ip: string | undefined;
        let isUnknown = false;

        if (hop.hosts && hop.hosts.length > 0) {
          hostname = hop.hosts[0].hostname;
          ip = hop.hosts[0].ip;
          nodeId = ip || `hop-${hopNum}`;
        } else {
          // Use same ID for all unknown hosts at the same hop number
          nodeId = `unknown-hop-${hopNum}`;
          isUnknown = true;
        }

        let node = nodeMap.get(nodeId);
        if (!node) {
          node = {
            id: nodeId,
            label: isUnknown ? '?' : `${hopNum}`,
            hopNumber: hopNum,
            paths: new Set([pathIndex]),
            packetLoss: parseFloat(hop.loss_pct || '0'),
            latency: parseFloat(hop.avg || '0'),
            hostname,
            ip,
            isUnknown,
          };
          nodeMap.set(nodeId, node);
        } else {
          // Update metrics for combined nodes (especially important for unknown hosts)
          const oldSize = node.paths.size;
          node.paths.add(pathIndex);
          
          // Average the metrics across all paths
          node.packetLoss = (node.packetLoss * oldSize + parseFloat(hop.loss_pct || '0')) / node.paths.size;
          node.latency = (node.latency * oldSize + parseFloat(hop.avg || '0')) / node.paths.size;
        }

        if (prevNode) {
          const linkId = `${prevNode.id}->${node.id}`;
          let link = linkMap.get(linkId);
          if (!link) {
            link = {
              id: linkId,
              source: prevNode.id,
              target: node.id,
              paths: new Set([pathIndex]),
            };
            linkMap.set(linkId, link);
          } else {
            link.paths.add(pathIndex);
          }
        }

        prevNode = node;
      });
    });

    this.nodes = Array.from(nodeMap.values());
    this.links = Array.from(linkMap.values());
  }

  private initializeSVG() {
    // Clear container
    d3.select(this.container).selectAll('*').remove();

    // Create SVG
    this.svg = d3.select(this.container)
      .append('svg')
      .attr('width', this.width + this.margin.left + this.margin.right)
      .attr('height', this.height + this.margin.top + this.margin.bottom);

    // Create main group
    this.g = this.svg.append('g')
      .attr('transform', `translate(${this.margin.left},${this.margin.top})`);

    // Create tooltip
    this.tooltip = d3.select(this.container)
      .append('div')
      .attr('class', 'network-tooltip')
      .style('position', 'absolute')
      .style('visibility', 'hidden')
            .style('padding', '10px')
      .style('border-radius', '5px')
      .style('font-size', '14px')
      .style('pointer-events', 'none')
      .style('z-index', '1000');

    // Setup zoom
    this.zoom = d3.zoom<SVGSVGElement, unknown>()
      .scaleExtent([0.3, 5])
      .on('zoom', (event) => {
        this.g.attr('transform', event.transform);
      });

    this.svg.call(this.zoom);

    // Add title
    this.svg.append('text')
      .attr('x', (this.width + this.margin.left + this.margin.right) / 2)
      .attr('y', 30)
      .attr('text-anchor', 'middle')
      .attr('class', 'network-title')
      .style('font-size', '20px')
      .style('font-weight', 'bold')
      .text('Network topology');
  }

  private createVisualization() {
    // Create force simulation
    this.simulation = d3.forceSimulation<Node>(this.nodes)
      .force('link', d3.forceLink<Node, Link>(this.links)
        .id(d => d.id)
        .distance(100))
      .force('charge', d3.forceManyBody().strength(-300))
      .force('collision', d3.forceCollide(this.nodeRadius + 5));

    if (this.layoutMode === 'hierarchical') {
      this.applyHierarchicalLayout();
    } else {
      this.simulation.force('center', d3.forceCenter(this.width / 2, this.height / 2));
    }

    // Create links
    const linkSelection = this.g.append('g')
      .attr('class', 'links')
      .selectAll('line')
      .data(this.links)
      .enter()
      .append('line')
      .style('stroke', 'var(--nw-text-subtle)')
      .attr('stroke-opacity', 0.6)
      .attr('stroke-width', d => Math.sqrt(d.paths.size) * 2);

    // Create nodes
    const nodeSelection = this.g.append('g')
      .attr('class', 'nodes')
      .selectAll('g')
      .data(this.nodes)
      .enter()
      .append('g')
      .attr('class', 'node')
      .call(this.createDragBehavior());

    // Add circles
    nodeSelection.append('circle')
      .attr('r', this.nodeRadius)
      .style('fill', d => this.getNodeColor(d))
      .style('stroke', 'var(--nw-surface)')
      .attr('stroke-width', 2)
      .style('cursor', 'pointer');

    // Add labels
    nodeSelection.append('text')
      .attr('dy', 5)
      .attr('text-anchor', 'middle')
      .attr('class', 'nw-node-label')
      .style('font-weight', 'bold')
      .style('pointer-events', 'none')
      .text(d => d.label);

    // Add hover and click interactions
    nodeSelection
      .on('mouseenter', (event, d) => this.showTooltip(event, d))
      .on('mousemove', (event) => this.moveTooltip(event))
      .on('mouseleave', () => this.hideTooltip())
      .on('click', (event, d) => {
        event.stopPropagation();
        if (this.onNodeClick) this.onNodeClick(d);
      });

    // Update positions on tick
    this.simulation.on('tick', () => {
      linkSelection
        .attr('x1', d => (d.source as Node).x!)
        .attr('y1', d => (d.source as Node).y!)
        .attr('x2', d => (d.target as Node).x!)
        .attr('y2', d => (d.target as Node).y!);

      nodeSelection
        .attr('transform', d => `translate(${d.x},${d.y})`);
    });

    // Add legend
    this.createLegend();
  }

  private applyHierarchicalLayout() {
    const xScale = d3.scaleLinear()
      .domain([1, d3.max(this.nodes, d => d.hopNumber)!])
      .range([50, this.width - 50]);

    const nodesByHop = d3.group(this.nodes, d => d.hopNumber);
    
    nodesByHop.forEach((nodes, hop) => {
      const x = xScale(hop);
      const ySpacing = this.height / (nodes.length + 1);
      
      nodes.forEach((node, i) => {
        node.fx = x;
        node.fy = ySpacing * (i + 1);
      });
    });

    this.simulation
      .force('x', d3.forceX<Node>(d => d.fx!).strength(1))
      .force('y', d3.forceY<Node>(d => d.fy!).strength(1));
  }

  private createDragBehavior() {
    return d3.drag<SVGGElement, Node>()
      .on('start', (event, d) => {
        if (!event.active) this.simulation.alphaTarget(0.3).restart();
        d.fx = d.x;
        d.fy = d.y;
      })
      .on('drag', (event, d) => {
        d.fx = event.x;
        d.fy = event.y;
      })
      .on('end', (event, d) => {
        if (!event.active) this.simulation.alphaTarget(0);
        if (this.layoutMode === 'force') {
          d.fx = null;
          d.fy = null;
        }
      });
  }

  private showTooltip(event: MouseEvent, d: Node) {
    let title = d.hostname || 'Unknown host';
    if (d.isUnknown) {
      title = `Unknown Host (Hop ${d.hopNumber})`;
    }
    
    const html = `
      <strong>${title}</strong><br/>
      ${d.ip ? `IP: ${d.ip}<br/>` : ''}
      ${!d.isUnknown ? `Hop: ${d.hopNumber}<br/>` : ''}
      Latency: ${d.latency.toFixed(2)} ms${d.paths.size > 1 ? ' (avg)' : ''}<br/>
      Packet Loss: ${d.packetLoss.toFixed(1)}%${d.paths.size > 1 ? ' (avg)' : ''}<br/>
      <!--Paths: ${Array.from(d.paths).join(', ')} (${d.paths.size} total)-->
    `;
    
    this.tooltip
      .html(html)
      .style('visibility', 'visible');
    
    this.moveTooltip(event);
  }

  private moveTooltip(event: MouseEvent) {
    const tooltipNode = this.tooltip.node();
    if (!tooltipNode) return;
    
    const rect = this.container.getBoundingClientRect();
    const x = event.clientX - rect.left + 10;
    const y = event.clientY - rect.top - 10;
    
    this.tooltip
      .style('left', `${x}px`)
      .style('top', `${y}px`);
  }

  private hideTooltip() {
    this.tooltip.style('visibility', 'hidden');
  }

  private getNodeColor(node: Node): string {
    if (node.isUnknown) return 'var(--nw-status-unknown)';
    
    // Five-step quality scale: each step is meaningful, so these stay literal.
    const packetLossColors = ['#22c55e', '#84cc16', '#eab308', '#f97316', '#ef4444'];
    const latencyColors = ['#22c55e', '#84cc16', '#eab308', '#f97316', '#ef4444'];
    
    const plIndex = Math.min(Math.floor(node.packetLoss / 20), 4);
    const latIndex = Math.min(Math.floor(node.latency / 40), 4);
    
    switch (this.colorMode) {
      case 'packetLoss':
        return packetLossColors[plIndex];
      case 'latency':
        return latencyColors[latIndex];
      default:
        const plColor = packetLossColors[plIndex];
        const latColor = latencyColors[latIndex];
        return d3.interpolateRgb(plColor, latColor)(0.5);
    }
  }

  private createLegend() {
    const legendData = [
      { color: '#22c55e', label: 'Excellent' },
      { color: '#84cc16', label: 'Good' },
      { color: '#eab308', label: 'Fair' },
      { color: '#f97316', label: 'Poor' },
      { color: '#ef4444', label: 'Critical' },
      { color: 'var(--nw-status-unknown)', label: 'Unknown' },
    ];

    const legend = this.svg.append('g')
      .attr('transform', `translate(${this.margin.left},${this.height + this.margin.top + 40})`);

    const items = legend.selectAll('.legend-item')
      .data(legendData)
      .enter()
      .append('g')
      .attr('transform', (d, i) => `translate(${i * 100},0)`);

    items.append('rect')
      .attr('width', 18)
      .attr('height', 18)
      .style('fill', d => d.color)
      .style('stroke', 'var(--nw-surface)')
      .attr('stroke-width', 1);

    items.append('text')
      .attr('x', 24)
      .attr('y', 14)
      .attr('class', 'legend-text')
      .text(d => d.label)
      .style('font-size', '12px');
  }

  public setLayout(mode: 'force' | 'hierarchical') {
    this.layoutMode = mode;
    
    if (mode === 'hierarchical') {
      this.applyHierarchicalLayout();
    } else {
      // Reset fixed positions
      this.nodes.forEach(node => {
        node.fx = null;
        node.fy = null;
      });
      this.simulation.force('center', d3.forceCenter(this.width / 2, this.height / 2));
    }
    
    this.simulation.alpha(1).restart();
  }

  public resetZoom() {
    this.svg.transition()
      .duration(750)
      .call(this.zoom.transform, d3.zoomIdentity);
  }

  public destroy() {
    this.simulation.stop();
    d3.select(this.container).selectAll('*').remove();
  }
}

// Type definitions
interface Node extends d3.SimulationNodeDatum {
  id: string;
  label: string;
  hopNumber: number;
  paths: Set<number>;
  packetLoss: number;
  latency: number;
  hostname?: string;
  ip?: string;
  isUnknown: boolean;
}

interface Link extends d3.SimulationLinkDatum<Node> {
  id: string;
  paths: Set<number>;
}
</script>

<style scoped>
.network-map-container {
  position: relative;
  width: 100%;
  background: var(--nw-bg);
  border-radius: 8px;
  overflow: hidden;
}

.controls {
  position: absolute;
  top: 10px;
  right: 10px;
  z-index: 100;
  background: var(--nw-surface);
  padding: 12px;
  border-radius: 6px;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.1);
  display: flex;
  gap: 10px;
  align-items: center;
  border: 1px solid var(--nw-border);
}

[data-theme="dark"] .controls {
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3);
}

.control-btn {
  padding: 6px 12px;
  background: var(--nw-accent-solid);
  color: var(--nw-on-accent);
  border: none;
  border-radius: 4px;
  cursor: pointer;
  font-size: 14px;
  transition: background 0.2s;
}

.control-btn:hover {
  background: color-mix(in srgb, var(--nw-accent-solid) 85%, black);
}

.control-select {
  padding: 6px 12px;
  border: 1px solid var(--nw-border);
  border-radius: 4px;
  font-size: 14px;
  background: var(--nw-surface);
  color: var(--nw-text);
  cursor: pointer;
}

.control-select option {
  background: var(--nw-surface);
  color: var(--nw-text);
}

.network-map {
  width: 100%;
  height: 700px;
  position: relative;
}

/* D3 elements are appended at runtime, so reach them with :deep() */
.network-map :deep(.network-tooltip) {
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.3);
  background: var(--nw-surface) !important;
  color: var(--nw-text) !important;
  border: 1px solid var(--nw-border);
}

:global(.node circle) {
  transition: transform 0.2s;
}

:global(.node:hover circle) {
  transform: scale(1.1);
}

/* Map text reads tokens directly, so it follows theme changes without a redraw.
   The halo (stroke painted under the fill) keeps labels legible over links and fills. */
.network-map :deep(.network-title) {
  fill: var(--nw-text);
}

.network-map :deep(.legend-text) {
  fill: var(--nw-text-muted);
}

.network-map :deep(.nw-node-label) {
  fill: var(--nw-text);
  stroke: var(--nw-surface);
  stroke-width: 3px;
  stroke-linejoin: round;
  paint-order: stroke;
}
</style>

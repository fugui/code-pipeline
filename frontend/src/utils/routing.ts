import { createModuleRouting } from '@code/common';
import {
  PIPELINE_BASE_PATH,
  resolveEffectiveEmbedded,
  resolvePipelineHostPath,
  resolvePipelinePath,
} from './routingPath';

const pipelineRouting = createModuleRouting(PIPELINE_BASE_PATH);

export const PipelineRoutingProvider = pipelineRouting.Provider;
export const usePipelineRouting = pipelineRouting.useRouting;
export const usePipelineNavigate = pipelineRouting.useNavigate;
export const PipelineLink = pipelineRouting.Link;

export {
  PIPELINE_BASE_PATH,
  resolveEffectiveEmbedded,
  resolvePipelineHostPath,
  resolvePipelinePath,
};

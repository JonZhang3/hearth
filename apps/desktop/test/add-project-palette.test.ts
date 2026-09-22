import { describe, expect, test } from 'bun:test';
import { ProjectIdSchema } from '@hearth/contracts';
import {
  errorMessage,
  isProjectMutation,
  joinNativePath,
  localProjectActivity,
  previousAddProjectStep,
  resolveLocalProjectResult,
  shouldNavigateBackFromForm,
} from '../src/renderer/features/projects/add-project-palette-logic';

describe('add project palette helpers', () => {
  test('joins selected parent directories using the host separator', () => {
    expect(joinNativePath('/Users/example/Projects/', 'hearth', 'darwin')).toBe(
      '/Users/example/Projects/hearth',
    );
    expect(joinNativePath('C:\\Projects\\', 'hearth', 'win32')).toBe('C:\\Projects\\hearth');
  });

  test('normalizes unknown failures for inline feedback', () => {
    expect(errorMessage(new Error('Clone failed'))).toBe('Clone failed');
    expect(errorMessage('Clone failed')).toBe('Clone failed');
  });

  test('returns from both forms to the source list', () => {
    expect(previousAddProjectStep('clone')).toBe('source');
    expect(previousAddProjectStep('create')).toBe('source');
    expect(previousAddProjectStep('source')).toBeUndefined();
  });

  test('uses Backspace as Back outside inputs unless clone or create is active', () => {
    expect(shouldNavigateBackFromForm('Backspace', 'BUTTON')).toBeTrue();
    expect(shouldNavigateBackFromForm('Backspace', 'DIV', 'picking-clone-parent')).toBeTrue();
    expect(shouldNavigateBackFromForm('Backspace', 'INPUT')).toBeFalse();
    expect(shouldNavigateBackFromForm('Backspace', 'DIV', 'cloning')).toBeFalse();
    expect(shouldNavigateBackFromForm('Backspace', 'DIV', 'creating')).toBeFalse();
    expect(shouldNavigateBackFromForm('Enter', 'DIV')).toBeFalse();
  });

  test('routes local folder results into confirmation or completion', () => {
    expect(resolveLocalProjectResult({ status: 'confirmation-required', path: '/folder' })).toEqual(
      {
        action: 'confirm',
        path: '/folder',
      },
    );
    expect(
      resolveLocalProjectResult({
        status: 'added',
        project: {
          project: {
            id: ProjectIdSchema.parse('project-1'),
            name: 'folder',
            rootPath: '/folder',
            vcs: 'none',
            createdAt: '2026-01-01T00:00:00.000Z',
            updatedAt: '2026-01-01T00:00:00.000Z',
          },
          workspaces: [],
        },
      }),
    ).toEqual({ action: 'close' });
  });

  test('maps local folder actions and blocks close only during Project mutations', () => {
    expect(localProjectActivity('initialize-git')).toBe('initializing-git');
    expect(localProjectActivity('folder')).toBe('opening-folder');
    expect(isProjectMutation('detecting-local')).toBeTrue();
    expect(isProjectMutation('initializing-git')).toBeTrue();
    expect(isProjectMutation('opening-folder')).toBeTrue();
    expect(isProjectMutation('cloning')).toBeTrue();
    expect(isProjectMutation('creating')).toBeTrue();
    expect(isProjectMutation('picking-local')).toBeFalse();
    expect(isProjectMutation('picking-clone-parent')).toBeFalse();
    expect(isProjectMutation('picking-create-parent')).toBeFalse();
  });
});

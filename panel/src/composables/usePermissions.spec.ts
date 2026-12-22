import { describe, it, expect } from 'vitest'
import { usePermissions, hasMinimumRole, getRoleDisplayName, getRoleBadgeClass, type PermissionFlags } from './usePermissions'

type Flag = Exclude<keyof PermissionFlags, 'roleLevel'>

// Matrix transcribed from docs/permissions.md (VIEWER, USER, ADMIN, OWNER).
const MATRIX: Record<Flag, [boolean, boolean, boolean, boolean]> = {
    canView: [true, true, true, true],
    canEdit: [false, true, true, true],
    canManage: [false, false, true, true],
    canOwn: [false, false, false, true],
    // Workspace operations
    canEditWorkspace: [false, false, true, true],
    canDeleteWorkspace: [false, false, false, true],
    canTransferOwnership: [false, false, false, true],
    // Member operations
    canInviteMembers: [false, false, true, true],
    canEditMembers: [false, false, true, true],
    canRemoveMembers: [false, false, true, true],
    // Agent operations
    canCreateAgent: [false, true, true, true],
    canEditAgent: [false, true, true, true],
    canDeleteAgent: [false, false, true, true],
    // Probe operations
    canCreateProbe: [false, true, true, true],
    canEditProbe: [false, true, true, true],
    canDeleteProbe: [false, false, true, true],
}

const ROLES = [
    // [role names that should be equivalent, column index in MATRIX, level]
    [['VIEWER', 'READ_ONLY'], 0, 1],
    [['USER', 'READ_WRITE'], 1, 2],
    [['ADMIN'], 2, 3],
    [['OWNER'], 3, 4],
] as const

describe('usePermissions', () => {
    for (const [names, col, level] of ROLES) {
        for (const role of names) {
            it(`${role} matches the docs/permissions.md matrix`, () => {
                const p = usePermissions(role)
                expect(p.roleLevel.value).toBe(level)
                for (const [flag, row] of Object.entries(MATRIX) as [Flag, boolean[]][]) {
                    expect(p[flag].value, `${role}.${flag}`).toBe(row[col])
                }
            })
        }
    }

    it('covers every flag the composable exposes', () => {
        const exposed = Object.keys(usePermissions('OWNER')).filter((k) => k !== 'roleLevel').sort()
        expect(exposed).toEqual(Object.keys(MATRIX).sort())
    })

    it('is case-insensitive', () => {
        expect(usePermissions('admin').canManage.value).toBe(true)
        expect(usePermissions('read_write').canEdit.value).toBe(true)
    })

    it.each([null, undefined, '', 'GUEST', 'superuser'])('grants nothing for %s', (role) => {
        const p = usePermissions(role as string)
        expect(p.roleLevel.value).toBe(0)
        for (const flag of Object.keys(MATRIX) as Flag[]) expect(p[flag].value).toBe(false)
    })
})

describe('hasMinimumRole', () => {
    it('compares across standard and legacy names', () => {
        expect(hasMinimumRole('OWNER', 'ADMIN')).toBe(true)
        expect(hasMinimumRole('ADMIN', 'ADMIN')).toBe(true)
        expect(hasMinimumRole('READ_WRITE', 'USER')).toBe(true)
        expect(hasMinimumRole('USER', 'READ_WRITE')).toBe(true)
        expect(hasMinimumRole('READ_ONLY', 'USER')).toBe(false)
        expect(hasMinimumRole('ADMIN', 'OWNER')).toBe(false)
        expect(hasMinimumRole('viewer', 'read_only')).toBe(true)
    })

    it('denies a missing user role', () => {
        expect(hasMinimumRole(undefined, 'VIEWER')).toBe(false)
        expect(hasMinimumRole('', 'VIEWER')).toBe(false)
    })

    it('denies an unknown user role against a known minimum', () => {
        expect(hasMinimumRole('GUEST', 'VIEWER')).toBe(false)
    })

    it('denies every role when the required role is unrecognised', () => {
        // An unknown/typo'd minRole fails closed, even for the highest role.
        expect(hasMinimumRole('GUEST', 'ADMN')).toBe(false)
        expect(hasMinimumRole('READ_ONLY', 'ADMN')).toBe(false)
        expect(hasMinimumRole('OWNER', 'ADMN')).toBe(false)
    })
})

describe('getRoleDisplayName', () => {
    it.each([
        ['OWNER', 'Owner'],
        ['ADMIN', 'Admin'],
        ['USER', 'User'],
        ['READ_WRITE', 'User'],
        ['VIEWER', 'Viewer'],
        ['read_only', 'Viewer'],
    ])('%s → %s', (role, name) => {
        expect(getRoleDisplayName(role)).toBe(name)
    })

    it('falls back to the raw role, then "Unknown"', () => {
        expect(getRoleDisplayName('CUSTOM')).toBe('CUSTOM')
        expect(getRoleDisplayName('')).toBe('Unknown')
        expect(getRoleDisplayName(undefined as unknown as string)).toBe('Unknown')
    })
})

describe('getRoleBadgeClass', () => {
    it('gives legacy names the same badge as their standard equivalent', () => {
        expect(getRoleBadgeClass('READ_WRITE')).toBe(getRoleBadgeClass('USER'))
        expect(getRoleBadgeClass('READ_ONLY')).toBe(getRoleBadgeClass('VIEWER'))
    })

    it('distinguishes owner, admin, user and viewer', () => {
        const classes = ['OWNER', 'ADMIN', 'USER', 'VIEWER'].map(getRoleBadgeClass)
        expect(new Set(classes).size).toBe(4)
    })

    it('falls back to bg-secondary', () => {
        expect(getRoleBadgeClass('CUSTOM')).toBe('bg-secondary')
        expect(getRoleBadgeClass(undefined as unknown as string)).toBe('bg-secondary')
    })
})

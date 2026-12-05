package com.example;

import com.example.service.AuditService;
import org.junit.jupiter.api.Test;

class UserServiceTest {
    @Test
    void audits() {
        new AuditService().audit();
    }

    private void unusedHelper() {} // dead
}

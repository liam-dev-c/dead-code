package com.example.web;

import com.example.dto.UserDto;
import com.example.service.AuditService;
import com.example.service.UserService;
import lombok.RequiredArgsConstructor;
import org.springframework.web.bind.annotation.*;

@RestController
@RequiredArgsConstructor
@RequestMapping("/users")
public class UserController {
    private final UserService userService;
    private final AuditService auditService; // dead

    @GetMapping("/{id}")
    public UserDto get(@PathVariable long id) {
        return userService.find(id);
    }

    private void helper() { // dead
        auditService.audit();
    }
}
